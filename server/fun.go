package main

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// Limits on /roll, chosen so a roll always fits comfortably in one message.
const (
	maxDice     = 20
	maxSides    = 1000
	maxModifier = 10000
)

// eightBallAnswers are the twenty classic replies.
var eightBallAnswers = []string{
	"It is certain.",
	"It is decidedly so.",
	"Without a doubt.",
	"Yes — definitely.",
	"You may rely on it.",
	"As I see it, yes.",
	"Most likely.",
	"Outlook good.",
	"Yes.",
	"Signs point to yes.",
	"Reply hazy, try again.",
	"Ask again later.",
	"Better not tell you now.",
	"Cannot predict now.",
	"Concentrate and ask again.",
	"Don't count on it.",
	"My reply is no.",
	"My sources say no.",
	"Outlook not so good.",
	"Very doubtful.",
}

// handleRoll runs /roll.
func (p *Plugin) handleRoll(rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	count, sides, modifier, err := parseDice(rest)
	if err != nil {
		return nil, err
	}

	rolls := make([]string, count)
	total := modifier
	for i := range count {
		value := rand.IntN(sides) + 1
		total += value
		rolls[i] = strconv.Itoa(value)
	}

	notation := formatDice(count, sides, modifier)

	// With one die and no modifier the breakdown just repeats the total.
	detail := ""
	if count > 1 || modifier != 0 {
		detail = " (" + strings.Join(rolls, " + ") + formatModifier(modifier) + ")"
	}

	if _, err := p.createPost(args.ChannelId, args.RootId, fmt.Sprintf(
		":game_die: %s rolled **%s**: **%d**%s", p.mention(args.UserId), notation, total, detail,
	)); err != nil {
		return nil, err
	}

	return &model.CommandResponse{}, nil
}

// parseDice reads notation such as "2d6+1", "d20" or "" (a single d6).
func parseDice(text string) (count, sides, modifier int, err error) {
	text = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(text), " ", ""))
	if text == "" {
		return 1, 6, 0, nil
	}

	badFormat := playerErrorf("I couldn't read `%s`. Try something like `/%s`, `/%s d20` or `/%s 2d6+1`.", text, cmdRoll, cmdRoll, cmdRoll)

	dice, rest, found := strings.Cut(text, "d")
	if !found {
		return 0, 0, 0, badFormat
	}

	count = 1
	if dice != "" {
		if count, err = strconv.Atoi(dice); err != nil {
			return 0, 0, 0, badFormat
		}
	}

	// The sides may be followed by a signed modifier, as in "6+1" or "20-2".
	sidesText := rest
	modifierText := ""
	if idx := strings.IndexAny(rest, "+-"); idx >= 0 {
		sidesText, modifierText = rest[:idx], rest[idx:]
	}

	if sides, err = strconv.Atoi(sidesText); err != nil {
		return 0, 0, 0, badFormat
	}

	if modifierText != "" {
		if modifier, err = strconv.Atoi(modifierText); err != nil {
			return 0, 0, 0, badFormat
		}
	}

	switch {
	case count < 1 || count > maxDice:
		return 0, 0, 0, playerErrorf("Roll between 1 and %d dice.", maxDice)
	case sides < 2 || sides > maxSides:
		return 0, 0, 0, playerErrorf("Dice need between 2 and %d sides.", maxSides)
	case modifier < -maxModifier || modifier > maxModifier:
		return 0, 0, 0, playerErrorf("Keep the modifier within ±%d.", maxModifier)
	}

	return count, sides, modifier, nil
}

// formatDice renders dice notation back for display.
func formatDice(count, sides, modifier int) string {
	return fmt.Sprintf("%dd%d%s", count, sides, formatModifier(modifier))
}

// formatModifier renders a modifier with its sign, or nothing when it is zero.
func formatModifier(modifier int) string {
	switch {
	case modifier > 0:
		return "+" + strconv.Itoa(modifier)
	case modifier < 0:
		return strconv.Itoa(modifier)
	default:
		return ""
	}
}

// handleFlip runs /flip.
func (p *Plugin) handleFlip(args *model.CommandArgs) (*model.CommandResponse, error) {
	result := "HEADS"
	emoji := ":coin:"
	if rand.IntN(2) == 1 {
		result = "TAILS"
	}

	if _, err := p.createPost(args.ChannelId, args.RootId, fmt.Sprintf(
		"%s %s flipped a coin: **%s**", emoji, p.mention(args.UserId), result,
	)); err != nil {
		return nil, err
	}

	return &model.CommandResponse{}, nil
}

// handleEightBall runs /8ball.
func (p *Plugin) handleEightBall(rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	question := strings.TrimSpace(rest)
	if question == "" {
		return nil, playerErrorf("Ask me something, for example `/%s will it rain today?`", cmdEightBall)
	}

	if len(question) > 300 {
		return nil, playerErrorf("That's a lot of question. Keep it under 300 characters.")
	}

	answer := eightBallAnswers[rand.IntN(len(eightBallAnswers))]

	if _, err := p.createPost(args.ChannelId, args.RootId, fmt.Sprintf(
		":8ball: %s asked: *%s*\n\n> **%s**", p.mention(args.UserId), question, answer,
	)); err != nil {
		return nil, err
	}

	return &model.CommandResponse{}, nil
}
