package main

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestParseDice(t *testing.T) {
	tests := []struct {
		input        string
		wantCount    int
		wantSides    int
		wantModifier int
	}{
		{"", 1, 6, 0},
		{"d6", 1, 6, 0},
		{"d20", 1, 20, 0},
		{"2d6", 2, 6, 0},
		{"2d6+1", 2, 6, 1},
		{"2d6-1", 2, 6, -1},
		{"3D8+10", 3, 8, 10},
		{" 2 d 6 + 1 ", 2, 6, 1},
	}

	for _, test := range tests {
		count, sides, modifier, err := parseDice(test.input)
		if err != nil {
			t.Errorf("parseDice(%q) returned an error: %v", test.input, err)
			continue
		}
		if count != test.wantCount || sides != test.wantSides || modifier != test.wantModifier {
			t.Errorf("parseDice(%q) = (%d, %d, %d), want (%d, %d, %d)",
				test.input, count, sides, modifier, test.wantCount, test.wantSides, test.wantModifier)
		}
	}
}

func TestParseDiceRejectsNonsense(t *testing.T) {
	for _, input := range []string{
		"apple",
		"6",
		"d",
		"xd6",
		"2d",
		"2dx",
		"2d6+x",
		"0d6",        // too few dice
		"21d6",       // too many dice
		"1d1",        // a one-sided die
		"1d1001",     // too many sides
		"1d6+100000", // modifier out of range
	} {
		if _, _, _, err := parseDice(input); err == nil {
			t.Errorf("parseDice(%q) was accepted, want an error", input)
		} else if _, ok := asPlayerError(err); !ok {
			t.Errorf("parseDice(%q) returned %v, which is not shown to the player", input, err)
		}
	}
}

func TestFormatDice(t *testing.T) {
	tests := []struct {
		count, sides, modifier int
		want                   string
	}{
		{1, 6, 0, "1d6"},
		{2, 6, 1, "2d6+1"},
		{2, 6, -1, "2d6-1"},
		{3, 20, 0, "3d20"},
	}

	for _, test := range tests {
		if got := formatDice(test.count, test.sides, test.modifier); got != test.want {
			t.Errorf("formatDice(%d, %d, %d) = %q, want %q", test.count, test.sides, test.modifier, got, test.want)
		}
	}
}

func TestRollStaysWithinRange(t *testing.T) {
	tp := newTestPlugin(t).start()

	total := regexp.MustCompile(`rolled \*\*2d6\+1\*\*: \*\*(-?\d+)\*\*`)

	// Repeat enough times to be confident the bounds hold rather than just
	// happening to hold once.
	for range 200 {
		tp.command(t, tp.you, "/roll 2d6+1")

		match := total.FindStringSubmatch(tp.api.lastMessage())
		if match == nil {
			t.Fatalf("could not read a total from: %s", tp.api.lastMessage())
		}

		value, err := strconv.Atoi(match[1])
		if err != nil {
			t.Fatalf("total %q is not a number: %v", match[1], err)
		}
		if value < 3 || value > 13 {
			t.Fatalf("2d6+1 produced %d, which is outside 3..13", value)
		}
	}
}

func TestRollShowsIndividualDice(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/roll 3d6")
	message := tp.api.lastMessage()

	// Three dice means two "+" separators inside the breakdown.
	breakdown := message[strings.Index(message, "("):]
	if got := strings.Count(breakdown, "+"); got != 2 {
		t.Errorf("expected 3 dice in the breakdown, found %d separators in %q", got, breakdown)
	}

	// A single die with no modifier adds nothing to explain.
	tp.command(t, tp.you, "/roll")
	if strings.Contains(tp.api.lastMessage(), "(") {
		t.Errorf("a single die should not print a breakdown: %s", tp.api.lastMessage())
	}
}

func TestFlip(t *testing.T) {
	tp := newTestPlugin(t).start()

	seen := map[string]bool{}
	for range 200 {
		tp.command(t, tp.you, "/flip")

		message := tp.api.lastMessage()
		switch {
		case strings.Contains(message, "**HEADS**"):
			seen["heads"] = true
		case strings.Contains(message, "**TAILS**"):
			seen["tails"] = true
		default:
			t.Fatalf("a flip produced neither result: %s", message)
		}
	}

	if len(seen) != 2 {
		t.Errorf("200 flips only ever produced %v", seen)
	}
}

func TestEightBall(t *testing.T) {
	tp := newTestPlugin(t).start()

	reply := tp.command(t, tp.you, "/8ball")
	requireContains(t, reply, "Ask me something", "8ball with no question")

	tp.command(t, tp.you, "/8ball will it rain today?")
	message := tp.api.lastMessage()
	requireContains(t, message, "will it rain today?", "8ball echoes the question")

	answered := false
	for _, answer := range eightBallAnswers {
		if strings.Contains(message, answer) {
			answered = true
			break
		}
	}
	if !answered {
		t.Errorf("8ball gave an answer that is not in its list: %s", message)
	}
}
