package main

import (
	"fmt"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// sweepInterval is how often the plugin looks for games that have run out of
// time. Games live for 24 hours, so this is frequent enough that the notice
// lands promptly without the scan being anywhere near hot.
const sweepInterval = 5 * time.Minute

// startSweeper launches the background loop that discards abandoned games.
func (p *Plugin) startSweeper() {
	p.sweeperStop = make(chan struct{})

	p.sweeperWG.Add(1)
	go func() {
		defer p.sweeperWG.Done()

		ticker := time.NewTicker(sweepInterval)
		defer ticker.Stop()

		for {
			select {
			case <-p.sweeperStop:
				return
			case <-ticker.C:
				p.sweepExpiredGames()
			}
		}
	}()
}

// stopSweeper shuts the loop down and waits for it to finish.
func (p *Plugin) stopSweeper() {
	if p.sweeperStop == nil {
		return
	}

	close(p.sweeperStop)
	p.sweeperWG.Wait()
	p.sweeperStop = nil
}

// sweepExpiredGames discards every game past its deadline and tells the player
// who was left waiting.
func (p *Plugin) sweepExpiredGames() {
	games, err := p.allGames()
	if err != nil {
		p.API.LogWarn("failed to list games for expiry sweep", "error", err.Error())
		return
	}

	now := time.Now()
	for _, g := range games {
		if !g.IsExpired(now) {
			continue
		}

		// Deleting the record is what claims the game for this node. In a
		// cluster every node sweeps, so only the one that wins the delete
		// sends the notice and nobody gets told twice.
		claimed, err := p.claimExpiredGame(g)
		if err != nil {
			p.API.LogWarn("failed to claim expired game", "game_id", g.ID, "error", err.Error())
			continue
		}
		if !claimed {
			continue
		}

		if err := p.unindexGame(g); err != nil {
			p.API.LogWarn("failed to unindex expired game", "game_id", g.ID, "error", err.Error())
		}

		if err := p.notifyAbandoned(g); err != nil {
			p.API.LogWarn("failed to send abandoned game notice", "game_id", g.ID, "error", err.Error())
		}
	}
}

// notifyAbandoned direct-messages the player who was left waiting.
func (p *Plugin) notifyAbandoned(g *Game) error {
	hours := int(gameTTL.Hours())
	where := p.channelDescription(g.ChannelID)

	if g.IsOpen() {
		return p.postDM(g.CreatorID, fmt.Sprintf(
			":hourglass: Nobody took up your **%s** challenge %s within %d hours, so I've cleared it away.\n\nStart a fresh one whenever you like.",
			gameLabel(g.Type), where, hours,
		))
	}

	stalled := p.waitingOn(g)
	if stalled == "" {
		// Neither player was specifically on the hook, so tell the person who
		// started it and leave it there.
		return p.postDM(g.CreatorID, fmt.Sprintf(
			":hourglass: Your **%s** game with %s %s ran out of time after %d hours, so I've cleared it away.",
			gameLabel(g.Type), p.mention(g.OpponentID), where, hours,
		))
	}

	waiting := g.Other(stalled)

	return p.postDM(waiting, fmt.Sprintf(
		":hourglass: %s didn't respond to your **%s** game %s within %d hours, so I've discarded it.\n\nStart a new one with `/%s` whenever you're ready.",
		p.mention(stalled), gameLabel(g.Type), where, hours, primaryTrigger(g.Type),
	))
}

// waitingOn names the player whose move was outstanding when time ran out, or
// an empty string if neither player was specifically holding things up.
func (p *Plugin) waitingOn(g *Game) string {
	switch g.Type {
	case GameRPS:
		if g.RPS == nil {
			return ""
		}
		// Whoever has not thrown yet is the hold-up. If neither has, the game
		// simply went nowhere and nobody is to blame.
		_, creatorChose := g.RPS.Choices[g.CreatorID]
		_, opponentChose := g.RPS.Choices[g.OpponentID]
		switch {
		case creatorChose && !opponentChose:
			return g.OpponentID
		case opponentChose && !creatorChose:
			return g.CreatorID
		default:
			return ""
		}

	case GameHangman:
		// The word setter has done their part; the guesser owes a guess.
		return g.OpponentID

	case GameTTT:
		if g.TTT == nil || g.TTT.TurnID == awaitingChallenger {
			return ""
		}
		return g.TTT.TurnID

	default:
		return ""
	}
}

// channelDescription renders a channel for use mid-sentence, as "in ~town-square"
// or simply "" when the name would not help.
func (p *Plugin) channelDescription(channelID string) string {
	channel, appErr := p.API.GetChannel(channelID)
	if appErr != nil || channel == nil || channel.Name == "" {
		return ""
	}

	// A DM or group channel's name is an internal ID, so it reads as noise.
	if channel.Type == model.ChannelTypeDirect || channel.Type == model.ChannelTypeGroup {
		return ""
	}

	return "in ~" + channel.Name
}
