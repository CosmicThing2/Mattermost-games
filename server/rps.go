package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// The three throws, stored in the game record.
const (
	throwRock     = "rock"
	throwPaper    = "paper"
	throwScissors = "scissors"
)

// beats maps a throw to the throw it defeats, along with the line we print
// when it wins.
var beats = map[string]struct {
	loser  string
	flavor string
}{
	throwRock:     {throwScissors, "Rock blunts Scissors"},
	throwPaper:    {throwRock, "Paper covers Rock"},
	throwScissors: {throwPaper, "Scissors cut Paper"},
}

var throwEmoji = map[string]string{
	throwRock:     ":fist_raised:",
	throwPaper:    ":raised_hand:",
	throwScissors: ":v:",
}

// throwName renders a throw for display, for example ":fist_raised: **Rock**".
func throwName(choice string) string {
	return fmt.Sprintf("%s **%s**", throwEmoji[choice], strings.ToUpper(choice[:1])+choice[1:])
}

// handleRPSStart runs /rps.
func (p *Plugin) handleRPSStart(rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	text, mention := trailingMention(rest)

	if isCancel(text) {
		return p.cancelGame(GameRPS, mention, args)
	}
	if text != "" {
		return nil, playerErrorf("`/%s` takes an optional opponent and nothing else. Try `/%s` or `/%s @username`.", cmdRPS, cmdRPS, cmdRPS)
	}

	opponentID, err := p.resolveOpponent(args.ChannelId, args.UserId, mention)
	if err != nil {
		return nil, err
	}

	if err := p.ensureNoExistingGame(GameRPS, args.ChannelId, args.UserId, opponentID); err != nil {
		return nil, err
	}

	g := &Game{
		ID:         model.NewId(),
		Type:       GameRPS,
		ChannelID:  args.ChannelId,
		TeamID:     args.TeamId,
		CreatorID:  args.UserId,
		OpponentID: opponentID,
		CreatedAt:  time.Now().UnixMilli(),
		RPS:        &RPSState{Choices: map[string]string{}},
	}

	if err := p.startGame(g); err != nil {
		return nil, err
	}

	if err := p.announceRPS(g); err != nil {
		return nil, err
	}

	return &model.CommandResponse{}, nil
}

// announceRPS posts the opening message with its three buttons and records the
// resulting post as the game's thread root.
func (p *Plugin) announceRPS(g *Game) error {
	var intro string
	if g.IsOpen() {
		intro = fmt.Sprintf(
			":fist_raised::raised_hand::v: %s wants to play **Rock Paper Scissors** — first to answer takes the challenge!",
			p.mention(g.CreatorID),
		)
	} else {
		intro = fmt.Sprintf(
			":fist_raised::raised_hand::v: %s has challenged %s to **Rock Paper Scissors**!",
			p.mention(g.CreatorID), p.mention(g.OpponentID),
		)
	}

	message := intro + fmt.Sprintf(
		"\n\nTap a button below, or type `/%s`, `/%s` or `/%s`. Your throw stays secret until you have both chosen.",
		cmdRock, cmdPaper, cmdScissors,
	)

	actions := make([]*model.PostAction, 0, 3)
	for _, choice := range []string{throwRock, throwPaper, throwScissors} {
		actions = append(actions, &model.PostAction{
			Id:   choice,
			Type: model.PostActionTypeButton,
			Name: throwName(choice),
			Integration: &model.PostActionIntegration{
				URL:     fmt.Sprintf("/plugins/%s%s", manifestID, routeRPSChoose),
				Context: map[string]any{contextGameID: g.ID, contextChoice: choice},
			},
		})
	}

	post, err := p.postWithActions(g.ChannelID, "", message, actions)
	if err != nil {
		return err
	}

	if _, err := p.updateGame(g.ID, func(stored *Game) error {
		stored.RootPostID = post.Id
		return nil
	}); err != nil {
		// The game is perfectly playable without a thread root; losing the
		// link only means follow-ups land in the channel instead.
		p.API.LogWarn("failed to record rps root post", "game_id", g.ID, "error", err.Error())
	}

	return nil
}

// handleRPSThrow runs /rock, /paper and /scissors.
func (p *Plugin) handleRPSThrow(choice, rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	_, mention := trailingMention(rest)

	g, err := p.selectGame(GameRPS, args.ChannelId, args.UserId, mention, true)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, playerErrorf("You don't have a Rock Paper Scissors game running here. Start one with `/%s`.", cmdRPS)
	}

	if err := p.recordThrow(g, args.UserId, choice); err != nil {
		return nil, err
	}

	return ephemeral("You threw %s. Keep it to yourself!", throwName(choice)), nil
}

// recordThrow stores one player's secret choice, claiming an open challenge if
// that is what the player is answering, and reveals the result once both
// players have chosen.
func (p *Plugin) recordThrow(g *Game, userID, choice string) error {
	if g.IsOpen() && g.CreatorID != userID {
		if err := p.ensureClaimAllowed(g, userID); err != nil {
			return err
		}

		claimed, err := p.claimGame(g.ID, userID, func(stored *Game) {
			stored.RPS.Choices[userID] = choice
		})
		if err != nil {
			if err == errGameGone {
				return playerErrorf("Too slow — somebody else took that challenge.")
			}
			return err
		}

		if err := p.post(claimed, fmt.Sprintf(
			"%s has taken the challenge and locked in a throw. Over to you, %s!",
			p.mention(userID), p.mention(claimed.CreatorID),
		)); err != nil {
			return err
		}

		return p.maybeRevealRPS(claimed)
	}

	if !g.HasPlayer(userID) {
		return playerErrorf("That game is between %s and %s.", p.mention(g.CreatorID), p.mention(g.OpponentID))
	}

	updated, err := p.updateGame(g.ID, func(stored *Game) error {
		if existing, ok := stored.RPS.Choices[userID]; ok {
			return playerErrorf("You already threw %s. No takebacks!", throwName(existing))
		}
		stored.RPS.Choices[userID] = choice
		return nil
	})
	if err != nil {
		if err == errGameGone {
			return playerErrorf("That game just finished.")
		}
		return err
	}

	if len(updated.RPS.Choices) < 2 {
		// An open challenge has no named opponent to wait on yet.
		waiting := "someone to take the challenge"
		if !updated.IsOpen() {
			waiting = p.mention(updated.Other(userID))
		}

		return p.post(updated, fmt.Sprintf(
			":lock: %s has made their choice. Waiting on %s…",
			p.mention(userID), waiting,
		))
	}

	return p.maybeRevealRPS(updated)
}

// maybeRevealRPS reveals and ends the game once both throws are in.
func (p *Plugin) maybeRevealRPS(g *Game) error {
	if len(g.RPS.Choices) < 2 {
		return nil
	}

	creatorThrow := g.RPS.Choices[g.CreatorID]
	opponentThrow := g.RPS.Choices[g.OpponentID]

	var outcome string
	switch {
	case creatorThrow == opponentThrow:
		outcome = fmt.Sprintf(":handshake: **It's a draw!** Go again with `/%s`.", cmdRPS)
	case beats[creatorThrow].loser == opponentThrow:
		outcome = fmt.Sprintf(":trophy: **%s wins!** %s.", p.mention(g.CreatorID), beats[creatorThrow].flavor)
	default:
		outcome = fmt.Sprintf(":trophy: **%s wins!** %s.", p.mention(g.OpponentID), beats[opponentThrow].flavor)
	}

	message := strings.Join([]string{
		"**Rock, paper, scissors… show!** :drum:",
		"",
		fmt.Sprintf("%s threw %s", p.mention(g.CreatorID), throwName(creatorThrow)),
		fmt.Sprintf("%s threw %s", p.mention(g.OpponentID), throwName(opponentThrow)),
		"",
		outcome,
	}, "\n")

	if err := p.post(g, message); err != nil {
		return err
	}

	return p.endGame(g)
}
