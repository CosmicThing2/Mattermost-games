package main

import (
	"time"
)

// Game types. These are used in storage keys, so changing them invalidates
// any games that are in flight at upgrade time.
const (
	GameRPS     = "rps"
	GameHangman = "hangman"
	GameTTT     = "ttt"
)

// gameTTL is how long a game survives without being finished. After this the
// sweeper discards it and tells the player who started it that their opponent
// never responded.
const gameTTL = 24 * time.Hour

// kvTTL is the expiry we hand to the KV store. It is deliberately longer than
// gameTTL so that the sweeper gets a chance to send the abandonment notice
// before the record disappears underneath it. If the sweeper never runs (the
// server was down, say) the KV expiry is still there as a backstop so games
// cannot accumulate forever.
const kvTTL = gameTTL + time.Hour

// Game is the record we persist for every game in flight. Exactly one of the
// three state pointers is non-nil, selected by Type.
type Game struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	ChannelID string `json:"channel_id"`
	TeamID    string `json:"team_id"`

	// CreatorID started the game. OpponentID is empty while the game is an
	// open challenge that nobody has claimed yet.
	CreatorID  string `json:"creator_id"`
	OpponentID string `json:"opponent_id"`

	// CreatedAt is Unix milliseconds, matching Mattermost's own convention.
	CreatedAt int64 `json:"created_at"`

	// RootPostID is the game's announcement post. Subsequent updates are
	// posted as replies so a game stays in one thread.
	RootPostID string `json:"root_post_id"`

	RPS     *RPSState     `json:"rps,omitempty"`
	Hangman *HangmanState `json:"hangman,omitempty"`
	TTT     *TTTState     `json:"ttt,omitempty"`
}

// RPSState holds each player's secret choice, keyed by user ID. A user ID is
// absent from the map until that player has chosen.
type RPSState struct {
	Choices map[string]string `json:"choices"`
}

// HangmanState tracks a single hangman round. The creator sets the word and
// does not guess; the opponent does all the guessing.
type HangmanState struct {
	// Word is the answer, upper-cased. It may contain spaces, hyphens and
	// apostrophes, which are revealed for free.
	Word string `json:"word"`
	// Guessed holds every letter tried so far, upper-cased, in order.
	Guessed []string `json:"guessed"`
	// Wrong counts incorrect letters. The game is lost at MaxWrong.
	Wrong    int `json:"wrong"`
	MaxWrong int `json:"max_wrong"`
}

// TTTState is a 3x3 board stored row-major: index 0 is A1, index 1 is B1,
// index 2 is C1, index 3 is A2, and so on. An empty string is an empty square.
type TTTState struct {
	Board [9]string `json:"board"`
	// TurnID is the user whose move it is.
	TurnID string `json:"turn_id"`
	// Marks maps a user ID to their mark, markX or markO.
	Marks map[string]string `json:"marks"`
}

// IsOpen reports whether the game is still an unclaimed open challenge.
func (g *Game) IsOpen() bool {
	return g.OpponentID == ""
}

// HasPlayer reports whether userID is one of the game's two players. An open
// challenge only has its creator.
func (g *Game) HasPlayer(userID string) bool {
	return userID == g.CreatorID || (g.OpponentID != "" && userID == g.OpponentID)
}

// Other returns the other player's user ID, or the empty string if userID is
// not in the game or the game is still open.
func (g *Game) Other(userID string) string {
	switch userID {
	case g.CreatorID:
		return g.OpponentID
	case g.OpponentID:
		return g.CreatorID
	default:
		return ""
	}
}

// ExpiresAt is the Unix millisecond timestamp at which the game is abandoned.
func (g *Game) ExpiresAt() int64 {
	return g.CreatedAt + gameTTL.Milliseconds()
}

// IsExpired reports whether the game has outlived gameTTL as of now.
func (g *Game) IsExpired(now time.Time) bool {
	return now.UnixMilli() >= g.ExpiresAt()
}
