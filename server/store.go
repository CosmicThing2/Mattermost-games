package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// Key prefixes for the plugin KV store.
//
//	gamePrefix + <game id>                       -> Game
//	idxPrefix + <type>:<channel id>:<user id>    -> []string of game IDs
//	openPrefix + <type>:<channel id>             -> []string of game IDs
//
// The indexes exist because the KV store has no prefix scan we can use on the
// hot path: when someone types a bare letter we need to find their live games
// in that channel in one read, and when they answer an open challenge we need
// to find the channel's unclaimed games without walking its membership.
const (
	gamePrefix = "game:"
	idxPrefix  = "idx:"
	openPrefix = "open:"
)

// casAttempts bounds the compare-and-set retry loops. Contention here is two
// people in the same game clicking at once, so a handful of tries is plenty.
const casAttempts = 8

// errConflict means a compare-and-set lost its race too many times running.
var errConflict = errors.New("storage conflict: please try again")

// errGameGone means the game vanished between reading and writing it, which
// normally means the other player just finished or forfeited it.
var errGameGone = errors.New("that game is no longer running")

func gameKey(gameID string) string {
	return gamePrefix + gameID
}

func indexKey(gameType, channelID, userID string) string {
	return fmt.Sprintf("%s%s:%s:%s", idxPrefix, gameType, channelID, userID)
}

func openKey(gameType, channelID string) string {
	return fmt.Sprintf("%s%s:%s", openPrefix, gameType, channelID)
}

// getGame loads a single game. It returns (nil, nil) when the game does not
// exist, so callers must check for nil rather than relying on the error.
func (p *Plugin) getGame(gameID string) (*Game, error) {
	raw, appErr := p.API.KVGet(gameKey(gameID))
	if appErr != nil {
		return nil, fmt.Errorf("failed to read game %s: %w", gameID, appErr)
	}
	if len(raw) == 0 {
		return nil, nil
	}

	var g Game
	if err := json.Unmarshal(raw, &g); err != nil {
		// A record we cannot parse is worse than no record: it would wedge
		// the player's channel forever. Drop it and carry on.
		p.API.LogWarn("discarding unreadable game record", "game_id", gameID, "error", err.Error())
		_ = p.API.KVDelete(gameKey(gameID))
		return nil, nil
	}

	return &g, nil
}

// putGame writes a game unconditionally, refreshing its KV expiry.
func (p *Plugin) putGame(g *Game) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return fmt.Errorf("failed to encode game: %w", err)
	}

	_, appErr := p.API.KVSetWithOptions(gameKey(g.ID), raw, model.PluginKVSetOptions{
		ExpireInSeconds: int64(kvTTL.Seconds()),
	})
	if appErr != nil {
		return fmt.Errorf("failed to write game %s: %w", g.ID, appErr)
	}

	return nil
}

// updateGame applies mutate to a stored game and writes it back atomically,
// retrying if another request changed the game in between. mutate may be
// called more than once and must not have side effects outside the Game it is
// handed. Returning an error from mutate aborts the update and surfaces that
// error to the caller unchanged.
func (p *Plugin) updateGame(gameID string, mutate func(g *Game) error) (*Game, error) {
	for range casAttempts {
		raw, appErr := p.API.KVGet(gameKey(gameID))
		if appErr != nil {
			return nil, fmt.Errorf("failed to read game %s: %w", gameID, appErr)
		}
		if len(raw) == 0 {
			return nil, errGameGone
		}

		var g Game
		if err := json.Unmarshal(raw, &g); err != nil {
			return nil, fmt.Errorf("failed to decode game %s: %w", gameID, err)
		}

		if err := mutate(&g); err != nil {
			return nil, err
		}

		next, err := json.Marshal(&g)
		if err != nil {
			return nil, fmt.Errorf("failed to encode game: %w", err)
		}

		ok, appErr := p.API.KVSetWithOptions(gameKey(gameID), next, model.PluginKVSetOptions{
			Atomic:          true,
			OldValue:        raw,
			ExpireInSeconds: int64(kvTTL.Seconds()),
		})
		if appErr != nil {
			return nil, fmt.Errorf("failed to write game %s: %w", gameID, appErr)
		}
		if ok {
			return &g, nil
		}
	}

	return nil, errConflict
}

// startGame persists a new game and indexes it against every known player.
func (p *Plugin) startGame(g *Game) error {
	if err := p.putGame(g); err != nil {
		return err
	}

	for _, userID := range p.indexedPlayers(g) {
		if err := p.addToIndex(g.Type, g.ChannelID, userID, g.ID); err != nil {
			// Roll back so we do not strand a game that nobody can reach.
			_ = p.endGame(g)
			return err
		}
	}

	if g.IsOpen() {
		if err := p.mutateIndex(openKey(g.Type, g.ChannelID), addID(g.ID)); err != nil {
			_ = p.endGame(g)
			return err
		}
	}

	return nil
}

// claimGame attaches an opponent to an open challenge and indexes it for them.
// It returns errGameGone if somebody else claimed it first.
func (p *Plugin) claimGame(gameID, opponentID string, onClaim func(g *Game)) (*Game, error) {
	g, err := p.updateGame(gameID, func(g *Game) error {
		if !g.IsOpen() {
			return errGameGone
		}
		g.OpponentID = opponentID
		if onClaim != nil {
			onClaim(g)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if err := p.addToIndex(g.Type, g.ChannelID, opponentID, g.ID); err != nil {
		return nil, err
	}

	if err := p.mutateIndex(openKey(g.Type, g.ChannelID), removeID(g.ID)); err != nil {
		p.API.LogWarn("failed to clear claimed challenge from open index", "game_id", g.ID, "error", err.Error())
	}

	return g, nil
}

// endGame removes a finished or abandoned game and unindexes it.
func (p *Plugin) endGame(g *Game) error {
	if appErr := p.API.KVDelete(gameKey(g.ID)); appErr != nil {
		return fmt.Errorf("failed to delete game %s: %w", g.ID, appErr)
	}

	return p.unindexGame(g)
}

// claimExpiredGame deletes a game only if it is unchanged since it was read.
// The node that wins the delete owns sending the abandonment notice, which is
// what stops a clustered deployment sending it more than once.
func (p *Plugin) claimExpiredGame(g *Game) (bool, error) {
	raw, appErr := p.API.KVGet(gameKey(g.ID))
	if appErr != nil {
		return false, fmt.Errorf("failed to re-read game %s: %w", g.ID, appErr)
	}
	if len(raw) == 0 {
		return false, nil
	}

	claimed, appErr := p.API.KVCompareAndDelete(gameKey(g.ID), raw)
	if appErr != nil {
		return false, fmt.Errorf("failed to claim game %s: %w", g.ID, appErr)
	}

	return claimed, nil
}

// unindexGame drops a game from every index that references it.
func (p *Plugin) unindexGame(g *Game) error {
	var firstErr error
	for _, userID := range p.indexedPlayers(g) {
		if err := p.removeFromIndex(g.Type, g.ChannelID, userID, g.ID); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if err := p.mutateIndex(openKey(g.Type, g.ChannelID), removeID(g.ID)); err != nil && firstErr == nil {
		firstErr = err
	}

	return firstErr
}

// indexedPlayers lists the users a game should be indexed under.
func (p *Plugin) indexedPlayers(g *Game) []string {
	players := []string{g.CreatorID}
	if g.OpponentID != "" {
		players = append(players, g.OpponentID)
	}
	return players
}

// readIndex returns the game IDs recorded at an index key, without checking
// that those games still exist.
func (p *Plugin) readIndex(key string) ([]string, []byte, error) {
	raw, appErr := p.API.KVGet(key)
	if appErr != nil {
		return nil, nil, fmt.Errorf("failed to read game index: %w", appErr)
	}
	if len(raw) == 0 {
		return nil, nil, nil
	}

	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil {
		p.API.LogWarn("discarding unreadable game index", "key", key, "error", err.Error())
		return nil, raw, nil
	}

	return ids, raw, nil
}

// writeIndex stores ids atomically against the oldValue it was read with.
// Writing an empty list deletes the key instead, so indexes do not linger.
func (p *Plugin) writeIndex(key string, ids []string, oldValue []byte) (bool, error) {
	if len(ids) == 0 {
		// KVSetWithOptions treats a nil value as a delete, and still honours
		// the atomic comparison, so this stays race-free.
		ok, appErr := p.API.KVSetWithOptions(key, nil, model.PluginKVSetOptions{
			Atomic:   true,
			OldValue: oldValue,
		})
		if appErr != nil {
			return false, fmt.Errorf("failed to clear game index: %w", appErr)
		}
		return ok, nil
	}

	raw, err := json.Marshal(ids)
	if err != nil {
		return false, fmt.Errorf("failed to encode game index: %w", err)
	}

	ok, appErr := p.API.KVSetWithOptions(key, raw, model.PluginKVSetOptions{
		Atomic:          true,
		OldValue:        oldValue,
		ExpireInSeconds: int64(kvTTL.Seconds()),
	})
	if appErr != nil {
		return false, fmt.Errorf("failed to write game index: %w", appErr)
	}

	return ok, nil
}

// mutateIndex applies mutate to an index list under compare-and-set.
func (p *Plugin) mutateIndex(key string, mutate func(ids []string) []string) error {
	for range casAttempts {
		ids, oldValue, err := p.readIndex(key)
		if err != nil {
			return err
		}

		next := mutate(slices.Clone(ids))
		if slices.Equal(ids, next) {
			return nil
		}

		ok, err := p.writeIndex(key, next, oldValue)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}

	return errConflict
}

func addID(gameID string) func([]string) []string {
	return func(ids []string) []string {
		if slices.Contains(ids, gameID) {
			return ids
		}
		return append(ids, gameID)
	}
}

func removeID(gameID string) func([]string) []string {
	return func(ids []string) []string {
		return slices.DeleteFunc(ids, func(id string) bool { return id == gameID })
	}
}

func (p *Plugin) addToIndex(gameType, channelID, userID, gameID string) error {
	return p.mutateIndex(indexKey(gameType, channelID, userID), addID(gameID))
}

func (p *Plugin) removeFromIndex(gameType, channelID, userID, gameID string) error {
	return p.mutateIndex(indexKey(gameType, channelID, userID), removeID(gameID))
}

// liveGames returns the user's games of one type in one channel, oldest first.
func (p *Plugin) liveGames(gameType, channelID, userID string) ([]*Game, error) {
	return p.gamesAt(indexKey(gameType, channelID, userID), nil)
}

// liveOpenGames returns the channel's unclaimed challenges of one type.
func (p *Plugin) liveOpenGames(gameType, channelID string) ([]*Game, error) {
	// A challenge that has since been claimed is no longer open, so it is
	// stale as far as this index is concerned even though the game lives on.
	return p.gamesAt(openKey(gameType, channelID), func(g *Game) bool { return g.IsOpen() })
}

// gamesAt resolves an index key into games, dropping any that have expired,
// vanished, or stopped matching keep. Those entries are pruned from the index
// as a side effect, which is what stops it drifting over time.
func (p *Plugin) gamesAt(key string, keep func(*Game) bool) ([]*Game, error) {
	ids, _, err := p.readIndex(key)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	now := time.Now()
	games := make([]*Game, 0, len(ids))
	var stale []string

	for _, id := range ids {
		g, err := p.getGame(id)
		if err != nil {
			return nil, err
		}
		if g == nil || g.IsExpired(now) || (keep != nil && !keep(g)) {
			stale = append(stale, id)
			continue
		}
		games = append(games, g)
	}

	for _, id := range stale {
		if err := p.mutateIndex(key, removeID(id)); err != nil {
			p.API.LogWarn("failed to prune stale game from index", "key", key, "game_id", id, "error", err.Error())
		}
	}

	return games, nil
}

// allGames scans every stored game. This is only for the expiry sweeper, which
// runs on a timer and has no other way to enumerate games.
func (p *Plugin) allGames() ([]*Game, error) {
	const perPage = 200

	var games []*Game
	for page := 0; ; page++ {
		keys, appErr := p.API.KVList(page, perPage)
		if appErr != nil {
			return nil, fmt.Errorf("failed to list plugin keys: %w", appErr)
		}

		for _, key := range keys {
			if !strings.HasPrefix(key, gamePrefix) {
				continue
			}
			g, err := p.getGame(strings.TrimPrefix(key, gamePrefix))
			if err != nil {
				p.API.LogWarn("failed to read game during sweep", "key", key, "error", err.Error())
				continue
			}
			if g != nil {
				games = append(games, g)
			}
		}

		if len(keys) < perPage {
			return games, nil
		}
	}
}
