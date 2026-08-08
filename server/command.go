package main

import (
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// Slash command triggers. The plugin registers each of these on activation.
const (
	cmdRPS      = "rps"
	cmdRock     = "rock"
	cmdPaper    = "paper"
	cmdScissors = "scissors"

	cmdHangman     = "hm"
	cmdHangmanLong = "hangman"

	cmdTTT     = "ttt"
	cmdTTTLong = "tictactoe"

	cmdRoll      = "roll"
	cmdFlip      = "flip"
	cmdEightBall = "8ball"
	cmdGames     = "games"
)

// genericFailure is what a player sees when something broke on our side. The
// real cause goes to the server log instead.
const genericFailure = "Something went wrong running that. It has been logged, so please try again in a moment."

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	trigger, rest := splitCommand(args.Command)

	response, err := p.dispatch(trigger, rest, args)
	if err != nil {
		if msg, ok := asPlayerError(err); ok {
			return ephemeral("%s", msg), nil
		}
		p.API.LogError("slash command failed", "trigger", trigger, "user_id", args.UserId, "error", err.Error())
		return ephemeral("%s", genericFailure), nil
	}

	return response, nil
}

// dispatch routes a command to its handler. Returning a playerError produces
// an ephemeral reply; any other error is logged and generalised.
func (p *Plugin) dispatch(trigger, rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	switch trigger {
	case cmdRPS:
		return p.handleRPSStart(rest, args)
	case cmdRock:
		return p.handleRPSThrow(throwRock, rest, args)
	case cmdPaper:
		return p.handleRPSThrow(throwPaper, rest, args)
	case cmdScissors:
		return p.handleRPSThrow(throwScissors, rest, args)
	case cmdHangman, cmdHangmanLong:
		return p.handleHangmanStart(rest, args)
	case cmdTTT, cmdTTTLong:
		return p.handleTTTStart(rest, args)
	case cmdRoll:
		return p.handleRoll(rest, args)
	case cmdFlip:
		return p.handleFlip(args)
	case cmdEightBall:
		return p.handleEightBall(rest, args)
	case cmdGames:
		return ephemeral("%s", helpText()), nil
	default:
		return ephemeral("I don't know `/%s`. Try `/%s` for the list.", trigger, cmdGames), nil
	}
}

// splitCommand pulls the trigger and the remaining argument text out of a raw
// command string such as "/hm the quick fox @jo".
func splitCommand(command string) (trigger, rest string) {
	command = strings.TrimSpace(command)
	command = strings.TrimPrefix(command, "/")

	trigger, rest, _ = strings.Cut(command, " ")
	return strings.ToLower(trigger), strings.TrimSpace(rest)
}

// trailingMention splits an optional "@username" off the end of an argument
// string, returning the remaining text and the mention (without the "@").
func trailingMention(rest string) (text, mention string) {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", ""
	}

	last := fields[len(fields)-1]
	if strings.HasPrefix(last, "@") && len(last) > 1 {
		return strings.Join(fields[:len(fields)-1], " "), strings.TrimPrefix(last, "@")
	}

	return strings.Join(fields, " "), ""
}

// isCancel reports whether the argument text is a request to abandon a game.
func isCancel(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "cancel", "quit", "resign", "forfeit", "stop":
		return true
	default:
		return false
	}
}

// selectGame decides which of a player's games an action applies to.
//
// mention narrows the choice to the game against that person. Without it, a
// single candidate is used directly and anything more is reported back so the
// player can disambiguate rather than have us guess wrong.
func (p *Plugin) selectGame(gameType, channelID, userID, mention string, includeClaimable bool) (*Game, error) {
	games, err := p.liveGames(gameType, channelID, userID)
	if err != nil {
		return nil, err
	}

	candidates := make([]*Game, 0, len(games)+1)
	for _, g := range games {
		// An open challenge the player created is theirs to cancel, but there
		// is nobody to play against yet.
		candidates = append(candidates, g)
	}

	if includeClaimable {
		open, err := p.openChallenges(gameType, channelID, userID)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, open...)
	}

	if mention != "" {
		targetID, err := p.resolveMention(channelID, userID, mention)
		if err != nil {
			return nil, err
		}
		for _, g := range candidates {
			if g.Other(userID) == targetID || (g.IsOpen() && g.CreatorID == targetID) {
				return g, nil
			}
		}
		return nil, playerErrorf("You don't have a %s game with %s in this channel.", gameLabel(gameType), p.mention(targetID))
	}

	switch len(candidates) {
	case 0:
		return nil, nil
	case 1:
		return candidates[0], nil
	default:
		return nil, p.ambiguousGameError(gameType, userID, candidates)
	}
}

// ambiguousGameError explains that a player is in more than one game and needs
// to say which one they mean.
func (p *Plugin) ambiguousGameError(gameType, userID string, candidates []*Game) error {
	names := make([]string, 0, len(candidates))
	for _, g := range candidates {
		other := g.Other(userID)
		if other == "" {
			other = g.CreatorID
		}
		names = append(names, p.mention(other))
	}

	return playerErrorf(
		"You have %d %s games running here (against %s), so I'm not sure which you mean. Add the opponent, for example `/%s @%s`.",
		len(candidates), gameLabel(gameType), strings.Join(names, " and "),
		primaryTrigger(gameType), strings.TrimPrefix(names[0], "@"),
	)
}

// openChallenges lists unclaimed challenges of a type in a channel that the
// given user could accept, which excludes their own.
func (p *Plugin) openChallenges(gameType, channelID, userID string) ([]*Game, error) {
	games, err := p.liveOpenGames(gameType, channelID)
	if err != nil {
		return nil, err
	}

	open := make([]*Game, 0, len(games))
	for _, g := range games {
		if g.CreatorID != userID {
			open = append(open, g)
		}
	}

	return open, nil
}

// cancelGame abandons one of the caller's games so a stuck game does not tie
// up the pair for the full 24 hours.
func (p *Plugin) cancelGame(gameType, mention string, args *model.CommandArgs) (*model.CommandResponse, error) {
	g, err := p.selectGame(gameType, args.ChannelId, args.UserId, mention, false)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, playerErrorf("You don't have a %s game running in this channel.", gameLabel(gameType))
	}

	if err := p.endGame(g); err != nil {
		return nil, err
	}

	message := fmt.Sprintf(":wastebasket: %s called off the %s game.", p.mention(args.UserId), gameLabel(gameType))
	if g.Type == GameHangman && g.Hangman != nil {
		message += fmt.Sprintf(" The word was **%s**.", g.Hangman.Word)
	}

	if err := p.post(g, message); err != nil {
		return nil, err
	}

	return &model.CommandResponse{}, nil
}

// helpText is the reply to /games.
func helpText() string {
	return strings.Join([]string{
		"### :video_game: Games",
		"",
		"**Rock Paper Scissors** — `/" + cmdRPS + " [@opponent]`",
		"Then tap a button on the post, or type `/" + cmdRock + "`, `/" + cmdPaper + "` or `/" + cmdScissors + "`.",
		"Your throw stays secret until you have both chosen.",
		"",
		"**Hangman** — `/" + cmdHangman + " <word> [@opponent]` (or `/" + cmdHangmanLong + "`)",
		"Your word is never shown in the channel. The other player guesses by typing a single letter.",
		"",
		"**Tic Tac Toe** — `/" + cmdTTT + " [@opponent]` (or `/" + cmdTTTLong + "`)",
		"Take turns by typing a square, like `B2`.",
		"",
		"**Also** — `/" + cmdRoll + " 2d6+1`, `/" + cmdFlip + "`, `/" + cmdEightBall + " <question>`",
		"",
		"---",
		"*Naming an opponent is optional: in a DM or a two-person channel I'll work it out, and in a bigger channel leaving it off posts an open challenge that anyone can accept.*",
		"*You can have one game of each type running per opponent, per channel. Run `/" + cmdRPS + " cancel`, `/" + cmdHangman + " cancel` or `/" + cmdTTT + " cancel` to abandon one.*",
		fmt.Sprintf("*Unanswered games are discarded after %d hours.*", int(gameTTL.Hours())),
	}, "\n")
}
