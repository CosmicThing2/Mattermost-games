package main

import (
	"strings"
	"testing"
)

func TestBeatsTableIsConsistent(t *testing.T) {
	// Every throw must beat exactly one other throw and be beaten by exactly
	// one, otherwise the game is not fair.
	beaten := map[string]int{}

	for choice, outcome := range beats {
		if _, ok := beats[outcome.loser]; !ok {
			t.Errorf("%q beats %q, which is not a throw", choice, outcome.loser)
		}
		if outcome.loser == choice {
			t.Errorf("%q beats itself", choice)
		}
		beaten[outcome.loser]++
	}

	if len(beats) != 3 {
		t.Fatalf("expected 3 throws, got %d", len(beats))
	}
	for choice, count := range beaten {
		if count != 1 {
			t.Errorf("%q is beaten by %d throws, want exactly 1", choice, count)
		}
	}
}

func TestRPSFullRound(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")

	// The opening post names both players and offers the buttons.
	requireContains(t, tp.api.lastMessage(), "@alex", "opening post")
	requireContains(t, tp.api.lastMessage(), "@sam", "opening post")

	// First throw: acknowledged privately, announced publicly, kept secret.
	private := tp.command(t, tp.you, "/rock")
	requireContains(t, private, "Rock", "private acknowledgement")

	announcement := tp.api.lastMessage()
	requireContains(t, announcement, "@alex", "lock-in announcement")
	requireContains(t, announcement, "made their choice", "lock-in announcement")
	requireNotContains(t, strings.ToLower(announcement), "rock", "lock-in announcement must not leak the throw")

	// Second throw completes the game and reveals everything.
	tp.command(t, tp.them, "/scissors")

	reveal := tp.api.lastMessage()
	requireContains(t, reveal, "Rock, paper, scissors", "reveal")
	requireContains(t, reveal, "Rock", "reveal")
	requireContains(t, reveal, "Scissors", "reveal")
	requireContains(t, reveal, "@alex wins", "reveal: rock beats scissors")

	// The finished game must not linger.
	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}
	if len(games) != 0 {
		t.Errorf("expected the finished game to be cleared, found %d", len(games))
	}

	if logs := tp.api.errorLogs(); len(logs) > 0 {
		t.Errorf("unexpected errors logged: %v", logs)
	}
}

func TestRPSDraw(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	tp.command(t, tp.you, "/paper")
	tp.command(t, tp.them, "/paper")

	requireContains(t, tp.api.lastMessage(), "draw", "reveal")
}

func TestRPSSecondThrowIsRejected(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	tp.command(t, tp.you, "/rock")

	reply := tp.command(t, tp.you, "/paper")
	requireContains(t, reply, "already threw", "second throw")

	// The game must still be waiting on the opponent rather than resolved.
	requireNotContains(t, tp.api.lastMessage(), "show!", "a second throw must not reveal")
}

func TestRPSOneGamePerOpponent(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")

	reply := tp.command(t, tp.you, "/rps @sam")
	requireContains(t, reply, "already have", "duplicate challenge")

	// The block is symmetric: the opponent cannot start the mirror game.
	reply = tp.command(t, tp.them, "/rps @alex")
	requireContains(t, reply, "already have", "mirrored duplicate challenge")
}

func TestRPSAllowsSeparateGamesWithDifferentOpponents(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")

	// A second game against somebody else is fine, which is the whole point
	// of scoping the limit to a pair rather than to a player.
	reply := tp.command(t, tp.you, "/rps @jo")
	requireNotContains(t, reply, "already have", "challenge to a different opponent")

	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}
	if len(games) != 2 {
		t.Fatalf("expected 2 games running, got %d", len(games))
	}
}

func TestRPSAmbiguousThrowAsksWhichGame(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	tp.command(t, tp.you, "/rps @jo")

	reply := tp.command(t, tp.you, "/rock")
	requireContains(t, reply, "not sure which", "ambiguous throw")

	// Naming the opponent resolves it.
	reply = tp.command(t, tp.you, "/rock @sam")
	requireContains(t, reply, "Rock", "disambiguated throw")
}

func TestRPSThrowWithoutGame(t *testing.T) {
	tp := newTestPlugin(t).start()

	reply := tp.command(t, tp.you, "/rock")
	requireContains(t, reply, "don't have a Rock Paper Scissors game", "throw with no game")
}

func TestRPSOpenChallengeIsClaimedByFirstResponder(t *testing.T) {
	tp := newTestPlugin(t).start()

	// No opponent named in a channel of three, so this is an open challenge.
	tp.command(t, tp.you, "/rps")
	requireContains(t, tp.api.lastMessage(), "first to answer", "open challenge")

	tp.command(t, tp.them, "/paper")
	requireContains(t, tp.api.lastMessage(), "@sam", "claim announcement")

	tp.command(t, tp.you, "/rock")

	reveal := tp.api.lastMessage()
	requireContains(t, reveal, "@sam wins", "reveal: paper beats rock")
}

// The challenger throwing first on an open challenge has nobody to be waiting
// on yet, so the announcement has to say so rather than name a blank.
func TestRPSOpenChallengeWaitsOnNobodyInParticular(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps")
	tp.command(t, tp.you, "/rock")

	announcement := tp.api.lastMessage()
	requireContains(t, announcement, "someone to take the challenge", "waiting announcement")
	requireNotContains(t, announcement, "@someone", "waiting announcement should not name a missing user")
}

// Tapping the button on an open challenge goes straight to the game by ID,
// skipping the usual lookup, so the one-game-per-opponent rule has to be
// re-checked at the moment the challenge is claimed.
func TestRPSClaimCannotCreateASecondGameWithTheSamePlayer(t *testing.T) {
	tp := newTestPlugin(t).start()

	// A direct game between the two of them.
	tp.command(t, tp.you, "/rps @sam")

	// Plus an open challenge from the same person.
	tp.command(t, tp.you, "/rps")

	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}

	var openID string
	for _, g := range games {
		if g.IsOpen() {
			openID = g.ID
		}
	}
	if openID == "" {
		t.Fatal("expected an open challenge to exist")
	}

	reply := tp.press(t, tp.them, openID, throwRock)
	requireContains(t, reply, "already have", "claiming a second game against the same player")

	// The challenge must still be unclaimed.
	claimed, err := tp.getGame(openID)
	if err != nil {
		t.Fatalf("getGame: %v", err)
	}
	if claimed == nil || !claimed.IsOpen() {
		t.Error("the open challenge should not have been claimed")
	}
}

func TestRPSCancel(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	tp.command(t, tp.you, "/rps cancel")

	requireContains(t, tp.api.lastMessage(), "called off", "cancel announcement")

	// Cancelling frees the pair to start again.
	reply := tp.command(t, tp.you, "/rps @sam")
	requireNotContains(t, reply, "already have", "challenge after cancelling")
}
