package main

import (
	"testing"
)

func TestTTTColumnWin(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")

	board := tp.api.lastMessage()
	requireContains(t, board, "**A**", "opening board has column headers")
	requireContains(t, board, "Your turn, @alex", "the challenger moves first")

	// Alex takes column A while Sam takes column B.
	tp.say(tp.you, "A1")
	tp.say(tp.them, "B1")
	tp.say(tp.you, "A2")
	tp.say(tp.them, "B2")
	tp.say(tp.you, "A3")

	win := tp.api.lastMessage()
	requireContains(t, win, "@alex wins", "winning message")
	requireContains(t, win, "Three", "winning message")
	requireNotContains(t, win, "Your turn", "a finished board should not ask for a move")

	assertNoGamesLeft(t, tp)
}

func TestTTTDraw(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")

	// X X O
	// O O X
	// X O X
	moves := []struct {
		player string
		square string
	}{
		{tp.you, "A1"}, {tp.them, "C1"},
		{tp.you, "B1"}, {tp.them, "A2"},
		{tp.you, "C2"}, {tp.them, "B2"},
		{tp.you, "A3"}, {tp.them, "B3"},
		{tp.you, "C3"},
	}
	for _, move := range moves {
		tp.say(move.player, move.square)
	}

	draw := tp.api.lastMessage()
	requireContains(t, draw, "draw", "final message")
	requireNotContains(t, draw, "wins", "a draw is not a win")

	assertNoGamesLeft(t, tp)
}

func TestTTTRejectsOutOfTurnMove(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")
	postsBefore := len(tp.api.messages())

	tp.say(tp.them, "A1")

	ephemerals := tp.api.ephemeralMessages()
	if len(ephemerals) == 0 {
		t.Fatal("expected a private nudge about moving out of turn")
	}
	requireContains(t, ephemerals[len(ephemerals)-1], "turn", "out of turn reply")

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("an out of turn move posted to the channel: posts went from %d to %d", postsBefore, got)
	}
}

func TestTTTRejectsOccupiedSquare(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")
	tp.say(tp.you, "B2")

	postsBefore := len(tp.api.messages())
	tp.say(tp.them, "B2")

	ephemerals := tp.api.ephemeralMessages()
	if len(ephemerals) == 0 {
		t.Fatal("expected a private nudge about the occupied square")
	}
	requireContains(t, ephemerals[len(ephemerals)-1], "already taken", "occupied square reply")

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("playing an occupied square posted to the channel: posts went from %d to %d", postsBefore, got)
	}

	// The turn must still belong to Sam after the rejected move.
	tp.say(tp.them, "A1")
	requireContains(t, tp.api.lastMessage(), "Your turn, @alex", "turn passes after a valid move")
}

func TestTTTDiagonalWin(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")

	tp.say(tp.you, "A1")
	tp.say(tp.them, "B1")
	tp.say(tp.you, "B2")
	tp.say(tp.them, "C1")
	tp.say(tp.you, "C3")

	requireContains(t, tp.api.lastMessage(), "@alex wins", "diagonal win")
}

func TestTTTOpenChallengeIsClaimedAfterTheOpeningMove(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt")
	requireContains(t, tp.api.lastMessage(), "anyone can answer", "open challenge")

	// Nobody may answer before the challenger has actually opened.
	tp.say(tp.them, "A1")
	ephemerals := tp.api.ephemeralMessages()
	if len(ephemerals) == 0 {
		t.Fatal("expected a private nudge about the challenger going first")
	}
	requireContains(t, ephemerals[len(ephemerals)-1], "goes first", "premature claim")

	tp.say(tp.you, "B2")
	requireContains(t, tp.api.lastMessage(), "Waiting for a challenger", "board after the opening move")

	tp.say(tp.them, "A1")
	requireContains(t, tp.api.lastMessage(), "Your turn, @alex", "board after the challenge is claimed")
}

func TestTTTIgnoresSquaresFromNonPlayers(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")
	postsBefore := len(tp.api.messages())

	tp.say("user_third_000000000000000", "A1")

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("a bystander moved: posts went from %d to %d", postsBefore, got)
	}
	if got := tp.api.ephemeralMessages(); len(got) != 0 {
		t.Errorf("a bystander's square should be silent, got %v", got)
	}
}

func TestTTTOneGamePerOpponent(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")

	reply := tp.command(t, tp.you, "/ttt @sam")
	requireContains(t, reply, "already have", "duplicate challenge")

	// A different opponent is still allowed.
	reply = tp.command(t, tp.you, "/tictactoe @jo")
	requireNotContains(t, reply, "already have", "challenge to a different opponent")
}

// A player in two games in one channel has to say which board they mean.
func TestTTTAmbiguousMoveAsksWhichGame(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/ttt @sam")
	tp.command(t, tp.you, "/ttt @jo")

	tp.say(tp.you, "A1")

	ephemerals := tp.api.ephemeralMessages()
	if len(ephemerals) == 0 {
		t.Fatal("expected a private nudge about the ambiguous move")
	}
	requireContains(t, ephemerals[len(ephemerals)-1], "not sure which", "ambiguous move")

	// Naming the opponent resolves it and the move lands.
	tp.say(tp.you, "A1 @sam")
	requireContains(t, tp.api.lastMessage(), "played `A1`", "disambiguated move")
}
