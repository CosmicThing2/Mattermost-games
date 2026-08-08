package main

import (
	"encoding/json"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// manifestID must match the id in plugin.json. It is used to build the URLs
// that interactive buttons post back to.
const manifestID = "com.cosmicthing2.games"

// routeRPSChoose receives a Rock Paper Scissors button press.
const routeRPSChoose = "/rps/choose"

// Keys in a button's integration context.
const (
	contextGameID = "game_id"
	contextChoice = "choice"
)

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == routeRPSChoose && r.Method == http.MethodPost {
		p.handleRPSButton(w, r)
		return
	}

	http.NotFound(w, r)
}

// handleRPSButton records a throw made by tapping a button on the game post.
func (p *Plugin) handleRPSButton(w http.ResponseWriter, r *http.Request) {
	// Mattermost sets this header for authenticated requests. Without it the
	// request did not come from a signed-in user and must not be trusted.
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		http.Error(w, "not authorised", http.StatusUnauthorized)
		return
	}

	var request model.PostActionIntegrationRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "could not read request", http.StatusBadRequest)
		return
	}

	gameID, _ := request.Context[contextGameID].(string)
	choice, _ := request.Context[contextChoice].(string)

	if gameID == "" {
		p.respondToAction(w, "That button is missing its game. Start a new one with `/"+cmdRPS+"`.")
		return
	}
	if _, valid := beats[choice]; !valid {
		p.respondToAction(w, "That isn't a throw I recognise.")
		return
	}

	g, err := p.getGame(gameID)
	if err != nil {
		p.API.LogError("failed to load game for button press", "game_id", gameID, "error", err.Error())
		p.respondToAction(w, genericFailure)
		return
	}
	if g == nil || g.Type != GameRPS {
		p.respondToAction(w, "That game has already finished.")
		return
	}

	if err := p.recordThrow(g, userID, choice); err != nil {
		if msg, ok := asPlayerError(err); ok {
			p.respondToAction(w, msg)
			return
		}
		p.API.LogError("button throw failed", "game_id", gameID, "user_id", userID, "error", err.Error())
		p.respondToAction(w, genericFailure)
		return
	}

	p.respondToAction(w, "You threw "+throwName(choice)+". Keep it to yourself!")
}

// respondToAction replies to a button press with text only that user sees.
func (p *Plugin) respondToAction(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(&model.PostActionIntegrationResponse{
		EphemeralText: message,
	}); err != nil {
		p.API.LogWarn("failed to write button response", "error", err.Error())
	}
}
