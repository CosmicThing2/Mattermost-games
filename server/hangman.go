package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// hangmanMaxWrong is the traditional six wrong guesses: head, body, two arms,
// two legs.
const hangmanMaxWrong = 6

// Bounds on the word a player may set. The lower bound keeps the game
// meaningful, the upper bound keeps the board readable on a phone.
const (
	hangmanMinLetters = 2
	hangmanMaxLength  = 60
)

// gallows holds one drawing per number of wrong guesses, from none to all six.
var gallows = [hangmanMaxWrong + 1]string{
	`  +---+
  |   |
      |
      |
      |
      |
=========`,
	`  +---+
  |   |
  O   |
      |
      |
      |
=========`,
	`  +---+
  |   |
  O   |
  |   |
      |
      |
=========`,
	`  +---+
  |   |
  O   |
 /|   |
      |
      |
=========`,
	`  +---+
  |   |
  O   |
 /|\  |
      |
      |
=========`,
	`  +---+
  |   |
  O   |
 /|\  |
 /    |
      |
=========`,
	`  +---+
  |   |
  O   |
 /|\  |
 / \  |
      |
=========`,
}

// handleHangmanStart runs /hm and /hangman.
func (p *Plugin) handleHangmanStart(rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	text, mention := trailingMention(rest)

	if isCancel(text) {
		return p.cancelGame(GameHangman, mention, args)
	}

	word, err := normaliseWord(text)
	if err != nil {
		return nil, err
	}

	opponentID, err := p.resolveOpponent(args.ChannelId, args.UserId, mention)
	if err != nil {
		return nil, err
	}

	if err := p.ensureNoExistingGame(GameHangman, args.ChannelId, args.UserId, opponentID); err != nil {
		return nil, err
	}

	g := &Game{
		ID:         model.NewId(),
		Type:       GameHangman,
		ChannelID:  args.ChannelId,
		TeamID:     args.TeamId,
		CreatorID:  args.UserId,
		OpponentID: opponentID,
		CreatedAt:  time.Now().UnixMilli(),
		Hangman: &HangmanState{
			Word:     word,
			Guessed:  []string{},
			MaxWrong: hangmanMaxWrong,
		},
	}

	if err := p.startGame(g); err != nil {
		return nil, err
	}

	post, err := p.createPost(g.ChannelID, "", p.hangmanBoard(g, ""))
	if err != nil {
		return nil, err
	}

	if _, err := p.updateGame(g.ID, func(stored *Game) error {
		stored.RootPostID = post.Id
		return nil
	}); err != nil {
		p.API.LogWarn("failed to record hangman root post", "game_id", g.ID, "error", err.Error())
	}

	return ephemeral("Your word is **%s**. It won't be shown in the channel until the game ends.", word), nil
}

// normaliseWord validates a proposed answer and upper-cases it. Spaces,
// hyphens and apostrophes are allowed and are revealed for free.
func normaliseWord(text string) (string, error) {
	word := strings.ToUpper(strings.Join(strings.Fields(text), " "))

	if word == "" {
		return "", playerErrorf("Give me a word to hide, for example `/%s pineapple @username`.", cmdHangman)
	}

	if len(word) > hangmanMaxLength {
		return "", playerErrorf("That's a bit long — keep it to %d characters or fewer.", hangmanMaxLength)
	}

	letters := 0
	for _, r := range word {
		switch {
		case r >= 'A' && r <= 'Z':
			letters++
		case r == ' ' || r == '-' || r == '\'':
		default:
			return "", playerErrorf("Words can only use letters, spaces, hyphens and apostrophes. `%c` won't work.", r)
		}
	}

	if letters < hangmanMinLetters {
		return "", playerErrorf("That needs at least %d letters to be worth guessing.", hangmanMinLetters)
	}

	return word, nil
}

// revealWord renders the answer with unguessed letters replaced by
// underscores. Non-letters are always shown.
func revealWord(word string, guessed []string) string {
	tried := make(map[rune]bool, len(guessed))
	for _, letter := range guessed {
		for _, r := range letter {
			tried[r] = true
		}
	}

	var b strings.Builder
	for i, r := range word {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch {
		case r < 'A' || r > 'Z':
			b.WriteRune(r)
		case tried[r]:
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}

	return b.String()
}

// isSolved reports whether every letter in the word has been guessed.
func isSolved(word string, guessed []string) bool {
	tried := make(map[rune]bool, len(guessed))
	for _, letter := range guessed {
		for _, r := range letter {
			tried[r] = true
		}
	}

	for _, r := range word {
		if r >= 'A' && r <= 'Z' && !tried[r] {
			return false
		}
	}

	return true
}

// hangmanBoard renders the drawing, the word so far and the guess tally.
// headline is an optional line placed above the board.
func (p *Plugin) hangmanBoard(g *Game, headline string) string {
	h := g.Hangman

	var lines []string
	if headline != "" {
		lines = append(lines, headline, "")
	}

	if g.IsOpen() {
		lines = append(lines, fmt.Sprintf(
			":performing_arts: %s has set a **Hangman** word — anyone can guess!", p.mention(g.CreatorID),
		))
	} else {
		lines = append(lines, fmt.Sprintf(
			":performing_arts: %s set a **Hangman** word for %s.", p.mention(g.CreatorID), p.mention(g.OpponentID),
		))
	}

	lines = append(lines,
		"",
		"```",
		gallows[min(h.Wrong, h.MaxWrong)],
		"",
		revealWord(h.Word, h.Guessed),
		"```",
	)

	remaining := h.MaxWrong - h.Wrong
	status := fmt.Sprintf("**%d** guess", remaining)
	if remaining != 1 {
		status += "es"
	}
	status += " left"

	if len(h.Guessed) > 0 {
		status += " · Tried: " + "`" + strings.Join(h.Guessed, "` `") + "`"
	}
	lines = append(lines, status, "", "_Type a single letter to guess._")

	return strings.Join(lines, "\n")
}

// guessLetter applies one letter to a hangman game, claiming an open challenge
// if that is what the guesser is answering.
func (p *Plugin) guessLetter(g *Game, userID, letter string) error {
	letter = strings.ToUpper(letter)

	if userID == g.CreatorID {
		return playerErrorf("You set this word — no guessing! Wait for %s.", p.mention(g.OpponentID))
	}

	if g.IsOpen() {
		if err := p.ensureClaimAllowed(g, userID); err != nil {
			return err
		}

		claimed, err := p.claimGame(g.ID, userID, func(stored *Game) {
			applyGuess(stored.Hangman, letter)
		})
		if err != nil {
			if err == errGameGone {
				return playerErrorf("Too slow — somebody else took that challenge.")
			}
			return err
		}

		return p.reportGuess(claimed, userID, letter)
	}

	if !g.HasPlayer(userID) {
		return playerErrorf("That game is between %s and %s.", p.mention(g.CreatorID), p.mention(g.OpponentID))
	}

	updated, err := p.updateGame(g.ID, func(stored *Game) error {
		if containsLetter(stored.Hangman.Guessed, letter) {
			return playerErrorf("You've already tried **%s**. Guesses so far: `%s`.", letter, strings.Join(stored.Hangman.Guessed, "` `"))
		}
		applyGuess(stored.Hangman, letter)
		return nil
	})
	if err != nil {
		if err == errGameGone {
			return playerErrorf("That game just finished.")
		}
		return err
	}

	return p.reportGuess(updated, userID, letter)
}

// applyGuess records a letter and charges a wrong guess if it is not in the
// word. It assumes the letter has not been tried before.
func applyGuess(h *HangmanState, letter string) {
	h.Guessed = append(h.Guessed, letter)
	if !strings.Contains(h.Word, letter) {
		h.Wrong++
	}
}

func containsLetter(guessed []string, letter string) bool {
	for _, existing := range guessed {
		if existing == letter {
			return true
		}
	}
	return false
}

// reportGuess posts the board after a guess, and ends the game on a win or a
// loss.
func (p *Plugin) reportGuess(g *Game, userID, letter string) error {
	h := g.Hangman
	hit := strings.Contains(h.Word, letter)

	switch {
	case isSolved(h.Word, h.Guessed):
		remaining := h.MaxWrong - h.Wrong
		message := strings.Join([]string{
			"## :tada: Correct! :confetti_ball: :partying_face:",
			"",
			fmt.Sprintf("%s got it — the word was **%s**.", p.mention(userID), h.Word),
			fmt.Sprintf("Solved with **%d** of %d guesses to spare. Nicely done!", remaining, h.MaxWrong),
		}, "\n")
		if err := p.post(g, message); err != nil {
			return err
		}
		return p.endGame(g)

	case h.Wrong >= h.MaxWrong:
		message := p.hangmanBoard(g, fmt.Sprintf(":skull: Out of guesses! The word was **%s**.", h.Word))
		message += fmt.Sprintf("\n\n%s takes this one. Better luck next time, %s!", p.mention(g.CreatorID), p.mention(userID))
		if err := p.post(g, message); err != nil {
			return err
		}
		return p.endGame(g)

	case hit:
		return p.post(g, p.hangmanBoard(g, fmt.Sprintf(":white_check_mark: **%s** — good call, %s!", letter, p.mention(userID))))

	default:
		return p.post(g, p.hangmanBoard(g, fmt.Sprintf(":x: No **%s** in there, %s.", letter, p.mention(userID))))
	}
}
