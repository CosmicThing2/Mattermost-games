package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

// press simulates tapping a Rock Paper Scissors button and returns the private
// text the player is shown.
func (tp *testPlugin) press(t *testing.T, userID, gameID, choice string) string {
	t.Helper()

	body, err := json.Marshal(&model.PostActionIntegrationRequest{
		UserId:    userID,
		ChannelId: tp.channelID,
		Context: map[string]any{
			contextGameID: gameID,
			contextChoice: choice,
		},
	})
	if err != nil {
		t.Fatalf("failed to build the request: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, routeRPSChoose, bytes.NewReader(body))
	request.Header.Set("Mattermost-User-Id", userID)

	recorder := httptest.NewRecorder()
	tp.ServeHTTP(nil, recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("button press returned %d, want 200", recorder.Code)
	}

	var response model.PostActionIntegrationResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("failed to read the response: %v", err)
	}

	return response.EphemeralText
}

// currentGameID returns the only game in play, failing if there is not exactly
// one.
func currentGameID(t *testing.T, tp *testPlugin) string {
	t.Helper()

	games, err := tp.allGames()
	if err != nil {
		t.Fatalf("allGames: %v", err)
	}
	if len(games) != 1 {
		t.Fatalf("expected exactly 1 game, found %d", len(games))
	}

	return games[0].ID
}

func TestButtonsPlayAFullRound(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	gameID := currentGameID(t, tp)

	reply := tp.press(t, tp.you, gameID, throwPaper)
	requireContains(t, reply, "Paper", "button acknowledgement")
	requireNotContains(t, strings.ToLower(tp.api.lastMessage()), "paper", "the channel must not learn the throw")

	tp.press(t, tp.them, gameID, throwRock)

	reveal := tp.api.lastMessage()
	requireContains(t, reveal, "@alex wins", "reveal: paper covers rock")

	assertNoGamesLeft(t, tp)
}

// A button press and a typed command are the same move, so mixing them must
// work and must still block a second throw.
func TestButtonAndCommandInterchange(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	gameID := currentGameID(t, tp)

	tp.command(t, tp.you, "/scissors")

	reply := tp.press(t, tp.you, gameID, throwRock)
	requireContains(t, reply, "already threw", "second throw via a button")

	tp.press(t, tp.them, gameID, throwPaper)
	requireContains(t, tp.api.lastMessage(), "@alex wins", "reveal: scissors cut paper")
}

func TestButtonRequiresAuthentication(t *testing.T) {
	tp := newTestPlugin(t).start()

	request := httptest.NewRequest(http.MethodPost, routeRPSChoose, bytes.NewReader([]byte("{}")))
	recorder := httptest.NewRecorder()

	// No Mattermost-User-Id header, so the request is not from a signed-in
	// user and must be turned away rather than trusted.
	tp.ServeHTTP(nil, recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("an unauthenticated press returned %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

// The user ID is taken from the header rather than the request body, so a
// forged body cannot make a move on somebody else's behalf.
func TestButtonIgnoresTheClaimedUserInTheBody(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	gameID := currentGameID(t, tp)

	body, err := json.Marshal(&model.PostActionIntegrationRequest{
		UserId:    tp.them, // claims to be Sam
		ChannelId: tp.channelID,
		Context: map[string]any{
			contextGameID: gameID,
			contextChoice: throwRock,
		},
	})
	if err != nil {
		t.Fatalf("failed to build the request: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, routeRPSChoose, bytes.NewReader(body))
	request.Header.Set("Mattermost-User-Id", tp.you) // but is signed in as Alex

	recorder := httptest.NewRecorder()
	tp.ServeHTTP(nil, recorder, request)

	// The throw must be recorded against Alex, so the game is still waiting
	// on Sam rather than resolved.
	requireContains(t, tp.api.lastMessage(), "@alex has made their choice", "throw attributed to the signed-in user")
}

func TestButtonOnAFinishedGame(t *testing.T) {
	tp := newTestPlugin(t).start()

	reply := tp.press(t, tp.you, "no_such_game_0000000000000", throwRock)
	requireContains(t, reply, "already finished", "button for a game that is gone")
}

func TestButtonWithAnUnknownChoice(t *testing.T) {
	tp := newTestPlugin(t).start()

	tp.command(t, tp.you, "/rps @sam")
	gameID := currentGameID(t, tp)

	reply := tp.press(t, tp.you, gameID, "dynamite")
	requireContains(t, reply, "isn't a throw", "unrecognised throw")
}

func TestUnknownRouteIs404(t *testing.T) {
	tp := newTestPlugin(t).start()

	request := httptest.NewRequest(http.MethodPost, "/nowhere", nil)
	request.Header.Set("Mattermost-User-Id", tp.you)

	recorder := httptest.NewRecorder()
	tp.ServeHTTP(nil, recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Errorf("an unknown route returned %d, want %d", recorder.Code, http.StatusNotFound)
	}
}
