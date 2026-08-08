package main

import (
	"testing"
	"time"
)

// backdate rewinds a game's clock so it looks older than the 24 hour limit.
func backdate(t *testing.T, tp *testPlugin, age time.Duration) *Game {
	t.Helper()

	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}
	if len(games) != 1 {
		t.Fatalf("expected exactly 1 game to backdate, found %d", len(games))
	}

	games[0].CreatedAt = time.Now().Add(-age).UnixMilli()
	if err := tp.putGame(games[0]); err != nil {
		t.Fatalf("putGame: %v", err)
	}

	return games[0]
}

func TestSweepDiscardsAbandonedHangmanAndTellsTheSetter(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	backdate(t, tp, gameTTL+time.Minute)

	tp.sweepExpiredGames()

	assertNoGamesLeft(t, tp)

	dms := tp.api.directMessages()
	if len(dms[tp.you]) != 1 {
		t.Fatalf("expected the setter to be told once, got %v", dms[tp.you])
	}
	requireContains(t, dms[tp.you][0], "@sam", "abandonment notice names the player who went quiet")
	requireContains(t, dms[tp.you][0], "didn't respond", "abandonment notice")

	if got := dms[tp.them]; len(got) != 0 {
		t.Errorf("the player who never responded should not be messaged, got %v", got)
	}
}

func TestSweepTellsWhoeverWasWaitingInRPS(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	tp.command(t, tp.them, "/rock")

	// Sam has thrown and Alex has not, so Sam is the one left waiting.
	backdate(t, tp, gameTTL+time.Minute)
	tp.sweepExpiredGames()

	dms := tp.api.directMessages()
	if len(dms[tp.them]) != 1 {
		t.Fatalf("expected the waiting player to be told once, got %v", dms[tp.them])
	}
	requireContains(t, dms[tp.them][0], "@alex", "abandonment notice names the player who went quiet")

	if got := dms[tp.you]; len(got) != 0 {
		t.Errorf("the player who went quiet should not be messaged, got %v", got)
	}
}

func TestSweepTellsTheChallengerNobodyAnswered(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps")
	backdate(t, tp, gameTTL+time.Minute)

	tp.sweepExpiredGames()

	dms := tp.api.directMessages()
	if len(dms[tp.you]) != 1 {
		t.Fatalf("expected the challenger to be told once, got %v", dms[tp.you])
	}
	requireContains(t, dms[tp.you][0], "Nobody took up", "unclaimed challenge notice")
}

func TestSweepLeavesLiveGamesAlone(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")

	// Just under the limit, so this game still has time on the clock.
	backdate(t, tp, gameTTL-time.Hour)
	tp.sweepExpiredGames()

	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}
	if len(games) != 1 {
		t.Fatalf("expected the live game to survive the sweep, found %d", len(games))
	}
	if dms := tp.api.directMessages(); len(dms) != 0 {
		t.Errorf("a live game should not produce a notice, got %v", dms)
	}
}

// Only one node in a cluster should send the notice, which the delete-to-claim
// step is what guarantees. Sweeping twice stands in for two nodes racing.
func TestSweepIsIdempotent(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	backdate(t, tp, gameTTL+time.Minute)

	tp.sweepExpiredGames()
	tp.sweepExpiredGames()

	if got := tp.api.directMessages()[tp.you]; len(got) != 1 {
		t.Errorf("expected exactly one notice, got %d: %v", len(got), got)
	}
}

// An expired game must stop blocking the pair even before the sweeper runs,
// otherwise a player could be locked out until the next tick.
func TestExpiredGameNoLongerBlocksANewOne(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	backdate(t, tp, gameTTL+time.Minute)

	reply := tp.command(t, tp.you, "/rps @sam")
	requireNotContains(t, reply, "already have", "challenge after the previous game expired")
}

// A game that has expired must not accept moves either.
func TestExpiredGameIgnoresMoves(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/hm apple @sam")
	backdate(t, tp, gameTTL+time.Minute)

	postsBefore := len(tp.api.messages())
	tp.say(tp.them, "a")

	if got := len(tp.api.messages()); got != postsBefore {
		t.Errorf("an expired game accepted a guess: posts went from %d to %d", postsBefore, got)
	}
}

func TestWaitingOn(t *testing.T) {
	creator, opponent := "creator", "opponent"

	tests := []struct {
		name string
		game *Game
		want string
	}{
		{
			name: "rps with nobody thrown blames neither",
			game: &Game{Type: GameRPS, CreatorID: creator, OpponentID: opponent, RPS: &RPSState{Choices: map[string]string{}}},
			want: "",
		},
		{
			name: "rps waits on whoever has not thrown",
			game: &Game{Type: GameRPS, CreatorID: creator, OpponentID: opponent, RPS: &RPSState{Choices: map[string]string{creator: throwRock}}},
			want: opponent,
		},
		{
			name: "rps blames the creator when only the opponent threw",
			game: &Game{Type: GameRPS, CreatorID: creator, OpponentID: opponent, RPS: &RPSState{Choices: map[string]string{opponent: throwRock}}},
			want: creator,
		},
		{
			name: "hangman always waits on the guesser",
			game: &Game{Type: GameHangman, CreatorID: creator, OpponentID: opponent, Hangman: &HangmanState{}},
			want: opponent,
		},
		{
			name: "tic tac toe waits on whoever has the turn",
			game: &Game{Type: GameTTT, CreatorID: creator, OpponentID: opponent, TTT: &TTTState{TurnID: opponent}},
			want: opponent,
		},
		{
			name: "tic tac toe blames neither while unclaimed",
			game: &Game{Type: GameTTT, CreatorID: creator, TTT: &TTTState{TurnID: awaitingChallenger}},
			want: "",
		},
	}

	p := &Plugin{}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := p.waitingOn(test.game); got != test.want {
				t.Errorf("waitingOn() = %q, want %q", got, test.want)
			}
		})
	}
}
