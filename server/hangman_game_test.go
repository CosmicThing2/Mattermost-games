package main

import (
	"strings"
	"testing"
)

func TestHangmanWin(t *testing.T) {
	tp := newTestPlugin(t).start()

	private := tp.command(t, tp.you, "/hm apple @sam")
	requireContains(t, private, "APPLE", "the setter is told their own word")

	// The opening board hides the word and offers six guesses.
	board := tp.api.lastMessage()
	requireContains(t, board, "_ _ _ _ _", "opening board")
	requireContains(t, board, "**6** guesses left", "opening board")
	requireNotContains(t, board, "APPLE", "opening board must not leak the word")

	tp.say(tp.them, "a")
	requireContains(t, tp.api.lastMessage(), "A _ _ _ _", "board after a correct guess")

	tp.say(tp.them, "z")
	afterMiss := tp.api.lastMessage()
	requireContains(t, afterMiss, "No **Z**", "board after a wrong guess")
	requireContains(t, afterMiss, "**5** guesses left", "board after a wrong guess")

	tp.say(tp.them, "p")
	tp.say(tp.them, "l")
	tp.say(tp.them, "e")

	win := tp.api.lastMessage()
	requireContains(t, win, "Correct!", "winning message")
	requireContains(t, win, ":tada:", "winning message should be celebratory")
	requireContains(t, win, "APPLE", "winning message reveals the word")
	requireContains(t, win, "@sam", "winning message names the guesser")

	assertNoGamesLeft(t, tp)
}

func TestHangmanLoss(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")

	// Six letters, none of them in APPLE.
	for _, letter := range []string{"b", "c", "d", "f", "g", "h"} {
		tp.say(tp.them, letter)
	}

	loss := tp.api.lastMessage()
	requireContains(t, loss, "Out of guesses", "losing message")
	requireContains(t, loss, "APPLE", "losing message reveals the word")

	// The full gallows should be drawn by the final guess.
	requireContains(t, loss, "/ \\  |", "losing board shows the complete drawing")

	assertNoGamesLeft(t, tp)
}

func TestHangmanRepeatedGuessIsRejected(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")

	tp.say(tp.them, "z")
	postsBefore := len(tp.api.messages())

	tp.say(tp.them, "z")

	ephemerals := tp.api.ephemeralMessages()
	if len(ephemerals) == 0 {
		t.Fatal("expected a private nudge about the repeated guess")
	}
	requireContains(t, ephemerals[len(ephemerals)-1], "already tried", "repeat guess reply")

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("a repeated guess should not post to the channel, posts went from %d to %d", postsBefore, got)
	}
}

func TestHangmanSetterCannotGuess(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	postsBefore := len(tp.api.messages())

	// The person who set the word typing a letter is just chatting, and must
	// neither count as a guess nor produce a nag.
	tp.say(tp.you, "a")

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("the setter typing a letter changed the channel: posts went from %d to %d", postsBefore, got)
	}
	if got := tp.api.ephemeralMessages(); len(got) != 0 {
		t.Errorf("the setter typing a letter should be silent, got %v", got)
	}
}

func TestHangmanIgnoresBystandersAndChatter(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	postsBefore := len(tp.api.messages())

	// Somebody who is not in the game.
	tp.say("user_third_000000000000000", "a")

	// And ordinary conversation from a player, none of which is a move.
	for _, chatter := range []string{"hello", "ok then", "3", "!", "a b c", "", "  "} {
		tp.say(tp.them, chatter)
	}

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("chatter changed the channel: posts went from %d to %d", postsBefore, got)
	}
	if got := tp.api.ephemeralMessages(); len(got) != 0 {
		t.Errorf("chatter should be silent, got %v", got)
	}
}

func TestHangmanOpenChallengeIsClaimedByFirstGuesser(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple")
	requireContains(t, tp.api.lastMessage(), "anyone can guess", "open challenge")

	tp.say(tp.them, "a")
	requireContains(t, tp.api.lastMessage(), "@sam", "board after the challenge is claimed")

	// Once claimed, a third party's letters are ignored again.
	postsBefore := len(tp.api.messages())
	tp.say("user_third_000000000000000", "p")
	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("a bystander moved in a claimed game: posts went from %d to %d", postsBefore, got)
	}
}

func TestHangmanWordIsNeverPostedWhilePlaying(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	tp.say(tp.them, "a")
	tp.say(tp.them, "p")

	for i, message := range tp.api.messages() {
		if strings.Contains(message, "APPLE") {
			t.Errorf("post %d leaked the word before the game ended:\n%s", i, message)
		}
	}
}

func TestHangmanRequiresAWord(t *testing.T) {
	tp := newTestPlugin(t).start()

	reply := tp.command(t, tp.you, "/hm")
	requireContains(t, reply, "Give me a word", "missing word")

	reply = tp.command(t, tp.you, "/hm @sam")
	requireContains(t, reply, "Give me a word", "opponent but no word")
}

func TestHangmanAcceptsMultiWordPhrases(t *testing.T) {
	tp := newTestPlugin(t).start()

	private := tp.command(t, tp.you, "/hangman red apple @sam")
	requireContains(t, private, "RED APPLE", "multi-word phrase")

	requireContains(t, tp.api.lastMessage(), "_ _ _   _ _ _ _ _", "board shows the space for free")
}

func TestHangmanCancelRevealsTheWord(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	tp.command(t, tp.you, "/hm cancel")

	cancel := tp.api.lastMessage()
	requireContains(t, cancel, "called off", "cancel announcement")
	requireContains(t, cancel, "APPLE", "cancel reveals the word")

	assertNoGamesLeft(t, tp)
}

func assertNoGamesLeft(t *testing.T, tp *testPlugin) {
	t.Helper()

	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}
	if len(games) != 0 {
		t.Errorf("expected no games left, found %d", len(games))
	}
}
