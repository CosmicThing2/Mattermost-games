package main

import (
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// MessageHasBeenPosted lets players make moves by typing them, rather than
// wrapping every move in a slash command.
//
// The hook is deliberately cheap and quiet. A message is only ever treated as
// a move when it is *exactly* a bare letter or a bare square reference, and
// when the person who sent it actually has a matching game running in that
// channel. Anything else returns immediately and the message is left alone.
func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	if post == nil || post.UserId == p.botID || post.ChannelId == "" {
		return
	}

	// System join/leave messages and the like are never moves.
	if post.Type != "" && post.Type != model.PostTypeDefault {
		return
	}

	token, mention, ok := parseMove(post.Message)
	if !ok {
		return
	}

	if letter, isLetter := asLetter(token); isLetter {
		p.handleTypedGuess(post, letter, mention)
		return
	}

	if index := parseSquare(token); index >= 0 {
		p.handleTypedMove(post, index, mention)
	}
}

// parseMove splits a message into a move token and an optional "@username"
// used to say which game the move belongs to. It reports false for anything
// that is not shaped like a move, which is the overwhelming majority of chat.
func parseMove(message string) (token, mention string, ok bool) {
	fields := strings.Fields(strings.TrimSpace(message))

	switch len(fields) {
	case 1:
		return fields[0], "", true
	case 2:
		if strings.HasPrefix(fields[1], "@") && len(fields[1]) > 1 {
			return fields[0], strings.TrimPrefix(fields[1], "@"), true
		}
	}

	return "", "", false
}

// asLetter reports whether token is a single ASCII letter, and returns it
// upper-cased.
func asLetter(token string) (string, bool) {
	if len(token) != 1 {
		return "", false
	}

	r := token[0]
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
		return strings.ToUpper(token), true
	}

	return "", false
}

// handleTypedGuess routes a bare letter to the sender's hangman game.
func (p *Plugin) handleTypedGuess(post *model.Post, letter, mention string) {
	g, err := p.selectGame(GameHangman, post.ChannelId, post.UserId, mention, true)
	if err != nil {
		p.replyToMove(post, err)
		return
	}
	if g == nil {
		// No game, so this was just somebody typing a letter. Say nothing.
		return
	}

	// The person who set the word is not guessing, they are talking. Staying
	// quiet here keeps the plugin from nagging them mid-conversation.
	if g.CreatorID == post.UserId {
		return
	}

	if err := p.guessLetter(g, post.UserId, letter); err != nil {
		p.replyToMove(post, err)
	}
}

// handleTypedMove routes a bare square reference to the sender's tic tac toe
// game.
func (p *Plugin) handleTypedMove(post *model.Post, index int, mention string) {
	g, err := p.selectGame(GameTTT, post.ChannelId, post.UserId, mention, true)
	if err != nil {
		p.replyToMove(post, err)
		return
	}
	if g == nil {
		return
	}

	if err := p.playSquare(g, post.UserId, index); err != nil {
		p.replyToMove(post, err)
	}
}

// replyToMove reports a failed typed move back to its sender only, so a
// mistyped move never clutters the channel.
func (p *Plugin) replyToMove(post *model.Post, err error) {
	if msg, ok := asPlayerError(err); ok {
		p.postEphemeral(post.UserId, post.ChannelId, post.RootId, msg)
		return
	}

	p.API.LogError("typed move failed", "user_id", post.UserId, "channel_id", post.ChannelId, "error", err.Error())
	p.postEphemeral(post.UserId, post.ChannelId, post.RootId, genericFailure)
}
