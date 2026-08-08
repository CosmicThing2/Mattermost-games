package main

import (
	"strings"
	"testing"
)

func TestNormaliseWord(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "simple word is upper-cased", input: "apple", want: "APPLE"},
		{name: "existing case is preserved as upper", input: "ApPle", want: "APPLE"},
		{name: "surrounding space is trimmed", input: "  apple  ", want: "APPLE"},
		{name: "inner runs of space collapse", input: "red   apple", want: "RED APPLE"},
		{name: "hyphens are allowed", input: "well-known", want: "WELL-KNOWN"},
		{name: "apostrophes are allowed", input: "it's", want: "IT'S"},

		{name: "empty is rejected", input: "", wantErr: true},
		{name: "space only is rejected", input: "   ", wantErr: true},
		{name: "single letter is too short", input: "a", wantErr: true},
		{name: "digits are rejected", input: "abc123", wantErr: true},
		{name: "punctuation is rejected", input: "what?", wantErr: true},
		{name: "over-long words are rejected", input: strings.Repeat("a", hangmanMaxLength+1), wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normaliseWord(test.input)

			if test.wantErr {
				if err == nil {
					t.Fatalf("normaliseWord(%q) = %q, want an error", test.input, got)
				}
				if _, ok := asPlayerError(err); !ok {
					t.Errorf("normaliseWord(%q) returned %v, which is not shown to the player", test.input, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("normaliseWord(%q) returned unexpected error: %v", test.input, err)
			}
			if got != test.want {
				t.Errorf("normaliseWord(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestRevealWord(t *testing.T) {
	tests := []struct {
		name    string
		word    string
		guessed []string
		want    string
	}{
		{
			name:    "nothing guessed",
			word:    "APPLE",
			guessed: nil,
			want:    "_ _ _ _ _",
		},
		{
			name:    "every occurrence of a letter is revealed at once",
			word:    "APPLE",
			guessed: []string{"P"},
			want:    "_ P P _ _",
		},
		{
			name:    "wrong guesses reveal nothing",
			word:    "APPLE",
			guessed: []string{"Z"},
			want:    "_ _ _ _ _",
		},
		{
			name:    "spaces are free",
			word:    "RED APPLE",
			guessed: nil,
			want:    "_ _ _   _ _ _ _ _",
		},
		{
			name:    "hyphens are free",
			word:    "WELL-KNOWN",
			guessed: []string{"W"},
			want:    "W _ _ _ - _ _ _ W _",
		},
		{
			name:    "fully solved",
			word:    "AB",
			guessed: []string{"A", "B"},
			want:    "A B",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := revealWord(test.word, test.guessed); got != test.want {
				t.Errorf("revealWord(%q, %v) = %q, want %q", test.word, test.guessed, got, test.want)
			}
		})
	}
}

func TestIsSolved(t *testing.T) {
	if isSolved("APPLE", []string{"A", "P", "L"}) {
		t.Error("APPLE should not be solved without E")
	}
	if !isSolved("APPLE", []string{"A", "P", "L", "E"}) {
		t.Error("APPLE should be solved once every letter is guessed")
	}

	// Spaces and hyphens are revealed for free, so they must not block a win.
	if !isSolved("RED-HOT", []string{"R", "E", "D", "H", "O", "T"}) {
		t.Error("a hyphenated word should be solvable without guessing the hyphen")
	}
	if !isSolved("A B", []string{"A", "B"}) {
		t.Error("a word with a space should be solvable without guessing the space")
	}
}

func TestApplyGuess(t *testing.T) {
	h := &HangmanState{Word: "APPLE", MaxWrong: hangmanMaxWrong}

	applyGuess(h, "P")
	if h.Wrong != 0 {
		t.Errorf("a correct guess should not cost a life, got %d", h.Wrong)
	}

	applyGuess(h, "Z")
	if h.Wrong != 1 {
		t.Errorf("a wrong guess should cost one life, got %d", h.Wrong)
	}

	if want := []string{"P", "Z"}; !equalStrings(h.Guessed, want) {
		t.Errorf("guessed = %v, want %v", h.Guessed, want)
	}
}

// Six wrong guesses must exhaust the game and no more, since that is what the
// gallows art is drawn for.
func TestApplyGuessExhaustsAtMaxWrong(t *testing.T) {
	h := &HangmanState{Word: "APPLE", MaxWrong: hangmanMaxWrong}

	for _, letter := range []string{"B", "C", "D", "F", "G", "H"} {
		applyGuess(h, letter)
	}

	if h.Wrong != hangmanMaxWrong {
		t.Fatalf("wrong = %d, want %d", h.Wrong, hangmanMaxWrong)
	}
	if isSolved(h.Word, h.Guessed) {
		t.Error("the word should not be solved")
	}
	if len(gallows) != hangmanMaxWrong+1 {
		t.Errorf("there are %d drawings for %d wrong guesses", len(gallows), hangmanMaxWrong)
	}
}

func TestContainsLetter(t *testing.T) {
	guessed := []string{"A", "P"}

	if !containsLetter(guessed, "A") {
		t.Error("A should already have been guessed")
	}
	if containsLetter(guessed, "Z") {
		t.Error("Z should not have been guessed")
	}
	if containsLetter(nil, "A") {
		t.Error("nothing has been guessed yet")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
