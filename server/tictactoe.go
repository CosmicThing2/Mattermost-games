package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// The two marks, stored in the game record.
const (
	markX = "X"
	markO = "O"
)

var markEmoji = map[string]string{
	markX: ":x:",
	markO: ":o:",
	"":    ":white_large_square:",
}

// tttLines are the eight ways to win, as board indices.
var tttLines = [8][3]int{
	{0, 1, 2}, {3, 4, 5}, {6, 7, 8}, // rows
	{0, 3, 6}, {1, 4, 7}, {2, 5, 8}, // columns
	{0, 4, 8}, {2, 4, 6}, // diagonals
}

// awaitingChallenger is the TurnID of an open game whose creator has already
// moved and is waiting for anyone to answer.
const awaitingChallenger = ""

// handleTTTStart runs /ttt and /tictactoe.
func (p *Plugin) handleTTTStart(rest string, args *model.CommandArgs) (*model.CommandResponse, error) {
	text, mention := trailingMention(rest)

	if isCancel(text) {
		return p.cancelGame(GameTTT, mention, args)
	}
	if text != "" {
		return nil, playerErrorf("`/%s` takes an optional opponent and nothing else. Try `/%s` or `/%s @username`.", cmdTTT, cmdTTT, cmdTTT)
	}

	opponentID, err := p.resolveOpponent(args.ChannelId, args.UserId, mention)
	if err != nil {
		return nil, err
	}

	if err := p.ensureNoExistingGame(GameTTT, args.ChannelId, args.UserId, opponentID); err != nil {
		return nil, err
	}

	// The challenger is always X and always moves first.
	marks := map[string]string{args.UserId: markX}
	if opponentID != openChallenge {
		marks[opponentID] = markO
	}

	g := &Game{
		ID:         model.NewId(),
		Type:       GameTTT,
		ChannelID:  args.ChannelId,
		TeamID:     args.TeamId,
		CreatorID:  args.UserId,
		OpponentID: opponentID,
		CreatedAt:  time.Now().UnixMilli(),
		TTT: &TTTState{
			TurnID: args.UserId,
			Marks:  marks,
		},
	}

	if err := p.startGame(g); err != nil {
		return nil, err
	}

	post, err := p.createPost(g.ChannelID, "", p.tttBoard(g, ""))
	if err != nil {
		return nil, err
	}

	if _, err := p.updateGame(g.ID, func(stored *Game) error {
		stored.RootPostID = post.Id
		return nil
	}); err != nil {
		p.API.LogWarn("failed to record tic tac toe root post", "game_id", g.ID, "error", err.Error())
	}

	return &model.CommandResponse{}, nil
}

// parseSquare turns "B2" or "2b" into a board index. It returns -1 if the text
// is not a square reference.
func parseSquare(text string) int {
	text = strings.TrimSpace(text)
	if len(text) != 2 {
		return -1
	}

	var col, row int = -1, -1
	for _, r := range strings.ToUpper(text) {
		switch {
		case r >= 'A' && r <= 'C':
			if col != -1 {
				return -1
			}
			col = int(r - 'A')
		case r >= '1' && r <= '3':
			if row != -1 {
				return -1
			}
			row = int(r - '1')
		default:
			return -1
		}
	}

	if col == -1 || row == -1 {
		return -1
	}

	return row*3 + col
}

// squareName is the inverse of parseSquare, for display.
func squareName(index int) string {
	return fmt.Sprintf("%c%d", 'A'+rune(index%3), index/3+1)
}

// tttWinner returns the mark occupying a complete line, or an empty string.
func tttWinner(board [9]string) string {
	for _, line := range tttLines {
		mark := board[line[0]]
		if mark != "" && board[line[1]] == mark && board[line[2]] == mark {
			return mark
		}
	}
	return ""
}

// tttFull reports whether every square is taken.
func tttFull(board [9]string) bool {
	for _, mark := range board {
		if mark == "" {
			return false
		}
	}
	return true
}

// tttBoard renders the grid as a table, plus whose turn it is. headline is an
// optional line placed above the board.
func (p *Plugin) tttBoard(g *Game, headline string) string {
	t := g.TTT

	var lines []string
	if headline != "" {
		lines = append(lines, headline, "")
	}

	if g.IsOpen() {
		lines = append(lines, fmt.Sprintf(
			":game_die: %s (%s) wants to play **Tic Tac Toe** — anyone can answer!",
			p.mention(g.CreatorID), markEmoji[markX],
		))
	} else {
		lines = append(lines, fmt.Sprintf(
			":game_die: **Tic Tac Toe** — %s %s vs %s %s",
			markEmoji[t.Marks[g.CreatorID]], p.mention(g.CreatorID),
			markEmoji[t.Marks[g.OpponentID]], p.mention(g.OpponentID),
		))
	}

	lines = append(lines,
		"",
		"|  | **A** | **B** | **C** |",
		"|:-:|:-:|:-:|:-:|",
	)
	for row := range 3 {
		cells := make([]string, 3)
		for col := range 3 {
			cells[col] = markEmoji[t.Board[row*3+col]]
		}
		lines = append(lines, fmt.Sprintf("| **%d** | %s |", row+1, strings.Join(cells, " | ")))
	}

	lines = append(lines, "")
	switch {
	case t.TurnID == awaitingChallenger:
		lines = append(lines, "_Waiting for a challenger — type a square like `B2` to take it._")
	default:
		lines = append(lines, fmt.Sprintf(
			"Your turn, %s (%s) — type a square like `B2`.",
			p.mention(t.TurnID), markEmoji[t.Marks[t.TurnID]],
		))
	}

	return strings.Join(lines, "\n")
}

// playSquare applies a move, claiming an open challenge where appropriate.
func (p *Plugin) playSquare(g *Game, userID string, index int) error {
	if g.IsOpen() && g.CreatorID != userID {
		if g.TTT.TurnID != awaitingChallenger {
			return playerErrorf("%s goes first — hold on until they've played.", p.mention(g.CreatorID))
		}

		if err := p.ensureClaimAllowed(g, userID); err != nil {
			return err
		}

		if g.TTT.Board[index] != "" {
			return playerErrorf("`%s` is already taken. Pick an empty square.", squareName(index))
		}

		claimed, err := p.claimGame(g.ID, userID, func(stored *Game) {
			stored.TTT.Marks[userID] = markO
			stored.TTT.Board[index] = markO
			stored.TTT.TurnID = stored.CreatorID
		})
		if err != nil {
			if err == errGameGone {
				return playerErrorf("Too slow — somebody else took that challenge.")
			}
			return err
		}

		return p.reportMove(claimed, userID, index)
	}

	if !g.HasPlayer(userID) {
		return playerErrorf("That game is between %s and %s.", p.mention(g.CreatorID), p.mention(g.OpponentID))
	}

	updated, err := p.updateGame(g.ID, func(stored *Game) error {
		if stored.TTT.TurnID != userID {
			if stored.TTT.TurnID == awaitingChallenger {
				return playerErrorf("You've had your go — waiting for someone to answer the challenge.")
			}
			return playerErrorf("It's %s's turn, not yours.", p.mention(stored.TTT.TurnID))
		}

		if stored.TTT.Board[index] != "" {
			return playerErrorf("`%s` is already taken by %s. Pick an empty square.", squareName(index), markEmoji[stored.TTT.Board[index]])
		}

		stored.TTT.Board[index] = stored.TTT.Marks[userID]

		// An unclaimed game hands the turn to nobody in particular until
		// somebody answers; a normal game alternates.
		if stored.IsOpen() {
			stored.TTT.TurnID = awaitingChallenger
		} else {
			stored.TTT.TurnID = stored.Other(userID)
		}

		return nil
	})
	if err != nil {
		if err == errGameGone {
			return playerErrorf("That game just finished.")
		}
		return err
	}

	return p.reportMove(updated, userID, index)
}

// reportMove posts the board after a move, ending the game on a win or a draw.
func (p *Plugin) reportMove(g *Game, userID string, index int) error {
	mark := g.TTT.Marks[userID]
	headline := fmt.Sprintf("%s %s played `%s`.", markEmoji[mark], p.mention(userID), squareName(index))

	if winner := tttWinner(g.TTT.Board); winner != "" {
		message := p.tttBoardFinal(g, headline) + fmt.Sprintf(
			"\n\n## :trophy: %s wins! :tada:\n\nThree %s in a row. Well played!",
			p.mention(userID), markEmoji[winner],
		)
		if err := p.post(g, message); err != nil {
			return err
		}
		return p.endGame(g)
	}

	if tttFull(g.TTT.Board) {
		message := p.tttBoardFinal(g, headline) + fmt.Sprintf(
			"\n\n:handshake: **It's a draw** — nobody blinked. Rematch? `/%s`", cmdTTT,
		)
		if err := p.post(g, message); err != nil {
			return err
		}
		return p.endGame(g)
	}

	return p.post(g, p.tttBoard(g, headline))
}

// tttBoardFinal renders a finished board, without the whose-turn footer.
func (p *Plugin) tttBoardFinal(g *Game, headline string) string {
	board := p.tttBoard(g, headline)

	// Drop the trailing prompt line and the blank line before it: once the
	// game is over there is no turn to take.
	lines := strings.Split(board, "\n")
	if len(lines) >= 2 {
		lines = lines[:len(lines)-2]
	}

	return strings.Join(lines, "\n")
}
