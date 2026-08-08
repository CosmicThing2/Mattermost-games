package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// openChallenge is the value resolveOpponent returns when the game should be
// left open for whoever responds first.
const openChallenge = ""

// playerError is a problem worth showing to the player verbatim, as opposed to
// an internal failure that should become a generic apology plus a server log.
type playerError struct {
	msg string
}

func (e *playerError) Error() string { return e.msg }

func playerErrorf(format string, args ...any) error {
	return &playerError{msg: fmt.Sprintf(format, args...)}
}

// resolveOpponent works out who a new game is against.
//
//   - An explicit @mention always wins, and is validated against the channel.
//   - With no mention, a channel with exactly two people (a DM, or a private
//     channel with just the two of you) resolves to the other person, because
//     there is only one thing it could mean.
//   - Otherwise the game is left open for the first person to respond.
func (p *Plugin) resolveOpponent(channelID, creatorID, mentionArg string) (string, error) {
	if mentionArg != "" {
		return p.resolveMention(channelID, creatorID, mentionArg)
	}

	channel, appErr := p.API.GetChannel(channelID)
	if appErr != nil {
		return "", fmt.Errorf("failed to read channel: %w", appErr)
	}

	if channel.Type == model.ChannelTypeDirect {
		otherID := otherDirectMember(channel.Name, creatorID)
		if otherID == "" {
			return "", playerErrorf("You can't play against yourself. Try this in a channel or a DM with someone else.")
		}
		return otherID, nil
	}

	// Reading three members is enough to tell "exactly two" from "more than
	// two" without paging through a big channel.
	members, appErr := p.API.GetChannelMembers(channelID, 0, 3)
	if appErr != nil {
		return "", fmt.Errorf("failed to read channel members: %w", appErr)
	}

	if len(members) == 2 {
		for _, member := range members {
			if member.UserId != creatorID {
				return member.UserId, nil
			}
		}
	}

	return openChallenge, nil
}

// resolveMention validates an explicit @username argument.
func (p *Plugin) resolveMention(channelID, creatorID, mentionArg string) (string, error) {
	username := strings.TrimPrefix(strings.TrimSpace(mentionArg), "@")
	if username == "" {
		return "", playerErrorf("I couldn't tell who you meant. Try `@username`.")
	}

	user, appErr := p.API.GetUserByUsername(username)
	if appErr != nil || user == nil {
		return "", playerErrorf("I couldn't find anyone called `@%s`.", username)
	}

	if user.Id == creatorID {
		return "", playerErrorf("You can't play against yourself.")
	}

	if user.IsBot {
		return "", playerErrorf("`@%s` is a bot, and bots are terrible at this. Pick a human.", username)
	}

	if user.DeleteAt != 0 {
		return "", playerErrorf("`@%s` is deactivated.", username)
	}

	if _, appErr := p.API.GetChannelMember(channelID, user.Id); appErr != nil {
		return "", playerErrorf("`@%s` isn't in this channel, so they wouldn't see the game.", username)
	}

	return user.Id, nil
}

// otherDirectMember pulls the other user out of a direct channel's name, which
// Mattermost stores as the two user IDs sorted and joined by "__". It returns
// an empty string for a self-DM.
func otherDirectMember(channelName, userID string) string {
	first, second, found := strings.Cut(channelName, "__")
	if !found {
		return ""
	}

	switch userID {
	case first:
		if second == first {
			return ""
		}
		return second
	case second:
		return first
	default:
		return ""
	}
}

// ensureNoExistingGame enforces the one-game-per-opponent rule. opponentID may
// be openChallenge, in which case it only checks that the player does not
// already have an unclaimed challenge of this type in this channel.
func (p *Plugin) ensureNoExistingGame(gameType, channelID, creatorID, opponentID string) error {
	games, err := p.liveGames(gameType, channelID, creatorID)
	if err != nil {
		return err
	}

	label := gameLabel(gameType)

	for _, g := range games {
		if g.IsOpen() {
			// An unclaimed challenge could be taken by anyone, including the
			// person being challenged now, so it blocks either kind of start.
			if g.CreatorID == creatorID {
				return playerErrorf(
					"You already have an open %s challenge in this channel, waiting for someone to respond. Finish that one first, or run `/%s cancel`.",
					label, primaryTrigger(gameType),
				)
			}
			continue
		}

		if g.Other(creatorID) == opponentID && opponentID != openChallenge {
			return playerErrorf(
				"You already have a %s game running with %s in this channel. One at a time! Finish it, or run `/%s cancel`.",
				label, p.mention(opponentID), primaryTrigger(gameType),
			)
		}
	}

	return nil
}

// ensureClaimAllowed re-checks the one-game-per-opponent rule at the moment
// somebody accepts an open challenge, which is the other way two games between
// the same pair could otherwise come into existence.
func (p *Plugin) ensureClaimAllowed(g *Game, claimantID string) error {
	games, err := p.liveGames(g.Type, g.ChannelID, claimantID)
	if err != nil {
		return err
	}

	for _, existing := range games {
		if existing.ID == g.ID {
			continue
		}
		if existing.Other(claimantID) == g.CreatorID {
			return playerErrorf(
				"You already have a %s game running with %s in this channel, so you can't take this one too.",
				gameLabel(g.Type), p.mention(g.CreatorID),
			)
		}
	}

	return nil
}

// gameLabel is the human name of a game type.
func gameLabel(gameType string) string {
	switch gameType {
	case GameRPS:
		return "Rock Paper Scissors"
	case GameHangman:
		return "Hangman"
	case GameTTT:
		return "Tic Tac Toe"
	default:
		return gameType
	}
}

// primaryTrigger is the slash command a player should reach for to manage a
// game of the given type.
func primaryTrigger(gameType string) string {
	switch gameType {
	case GameRPS:
		return cmdRPS
	case GameHangman:
		return cmdHangman
	case GameTTT:
		return cmdTTT
	default:
		return cmdGames
	}
}

// asPlayerError unwraps a playerError, reporting whether err was one.
func asPlayerError(err error) (string, bool) {
	var pe *playerError
	if errors.As(err, &pe) {
		return pe.msg, true
	}
	return "", false
}
