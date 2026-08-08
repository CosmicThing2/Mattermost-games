package main

import (
	"testing"
)

func TestParseSquare(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"A1", 0},
		{"B1", 1},
		{"C1", 2},
		{"A2", 3},
		{"B2", 4},
		{"C2", 5},
		{"A3", 6},
		{"B3", 7},
		{"C3", 8},

		// Case and ordering are both forgiving.
		{"a1", 0},
		{"c3", 8},
		{"1A", 0},
		{"3c", 8},
		{" b2 ", 4},

		// Anything that is not a square.
		{"", -1},
		{"A", -1},
		{"1", -1},
		{"D1", -1},
		{"A4", -1},
		{"AA", -1},
		{"11", -1},
		{"A1B", -1},
		{"a-", -1},
	}

	for _, test := range tests {
		if got := parseSquare(test.input); got != test.want {
			t.Errorf("parseSquare(%q) = %d, want %d", test.input, got, test.want)
		}
	}
}

func TestSquareNameRoundTrips(t *testing.T) {
	for index := range 9 {
		name := squareName(index)
		if got := parseSquare(name); got != index {
			t.Errorf("squareName(%d) = %q, which parsed back to %d", index, name, got)
		}
	}
}

func TestTTTWinner(t *testing.T) {
	tests := []struct {
		name  string
		board [9]string
		want  string
	}{
		{
			name:  "empty board has no winner",
			board: [9]string{},
			want:  "",
		},
		{
			name:  "top row",
			board: [9]string{markX, markX, markX, markO, markO, "", "", "", ""},
			want:  markX,
		},
		{
			name:  "middle row",
			board: [9]string{"", "", "", markO, markO, markO, markX, markX, ""},
			want:  markO,
		},
		{
			name:  "left column",
			board: [9]string{markX, markO, "", markX, markO, "", markX, "", ""},
			want:  markX,
		},
		{
			name:  "right column",
			board: [9]string{"", markX, markO, markX, "", markO, "", "", markO},
			want:  markO,
		},
		{
			name:  "leading diagonal",
			board: [9]string{markX, markO, markO, "", markX, "", "", "", markX},
			want:  markX,
		},
		{
			name:  "counter diagonal",
			board: [9]string{markX, markX, markO, "", markO, "", markO, "", ""},
			want:  markO,
		},
		{
			name:  "full board with no line",
			board: [9]string{markX, markO, markX, markX, markO, markO, markO, markX, markX},
			want:  "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := tttWinner(test.board); got != test.want {
				t.Errorf("tttWinner() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestTTTFull(t *testing.T) {
	var empty [9]string
	if tttFull(empty) {
		t.Error("an empty board should not be full")
	}

	almost := [9]string{markX, markO, markX, markX, markO, markO, markO, markX, ""}
	if tttFull(almost) {
		t.Error("a board with one free square should not be full")
	}

	full := almost
	full[8] = markX
	if !tttFull(full) {
		t.Error("a board with every square taken should be full")
	}
}

// A draw must be reported as a draw rather than a win, which is the case the
// win check and the full check have to agree on.
func TestTTTDrawIsNotAWin(t *testing.T) {
	// X O X
	// X O O
	// O X X
	board := [9]string{markX, markO, markX, markX, markO, markO, markO, markX, markX}

	if !tttFull(board) {
		t.Fatal("expected the board to be full")
	}
	if winner := tttWinner(board); winner != "" {
		t.Errorf("expected no winner, got %q", winner)
	}
}
