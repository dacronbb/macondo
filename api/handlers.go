package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/domino14/macondo/config"
)

// Handlers holds reference to the game session for all HTTP handlers.
type Handlers struct {
	session *GameSession
	config  *config.Config
}

// NewHandlers creates a new Handlers with a fresh session.
func NewHandlers(cfg *config.Config) *Handlers {
	return &Handlers{
		session: NewGameSession(cfg),
		config:  cfg,
	}
}

// HandleNewGame creates a new game.
// POST /api/game/new
func (h *Handlers) HandleNewGame(w http.ResponseWriter, r *http.Request) {
	var req NewGameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	rule := parseChallengeRule(req.ChallengeRule)
	err := h.session.NewGame(req.Lexicon, req.LetterDist, req.BoardLayout, rule)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	state, _ := h.session.GetGameState()
	writeOK(w, state)
}

// HandleLoadGame loads a game from GCG, CGP, or Woogles.
// POST /api/game/load
func (h *Handlers) HandleLoadGame(w http.ResponseWriter, r *http.Request) {
	var req LoadRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	var err error
	switch strings.ToLower(req.Source) {
	case "cgp":
		err = h.session.LoadCGP(req.Content)
	case "gcg":
		err = h.session.LoadGCG(req.Content)
	case "woogles":
		err = h.session.LoadWoogles(req.GameID)
	default:
		writeError(w, http.StatusBadRequest, "source must be 'cgp', 'gcg', or 'woogles'")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	state, _ := h.session.GetGameState()
	writeOK(w, state)
}

// HandleGetState returns the current game state.
// GET /api/game/state
func (h *Handlers) HandleGetState(w http.ResponseWriter, r *http.Request) {
	state, err := h.session.GetGameState()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, state)
}

// HandlePlayMove plays a move.
// POST /api/game/move
func (h *Handlers) HandlePlayMove(w http.ResponseWriter, r *http.Request) {
	var req MoveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	var state *GameState
	var err error

	if req.MoveIndex > 0 {
		state, err = h.session.PlayMoveFromList(req.MoveIndex)
	} else {
		state, err = h.session.PlayMove(req.Coords, req.Tiles, req.IsPass, req.IsExchange)
	}

	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, state)
}

// HandleScoreMove returns the score of a placement move without playing it.
// POST /api/game/score
func (h *Handlers) HandleScoreMove(w http.ResponseWriter, r *http.Request) {
	var req MoveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	score, err := h.session.ScoreMove(req.Coords, req.Tiles)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]int{"score": score})
}

// HandleGenerate generates moves for the current position.
// POST /api/game/generate
func (h *Handlers) HandleGenerate(w http.ResponseWriter, r *http.Request) {
	var req GenerateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	moves, err := h.session.GenerateMoves(req.NumPlays)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, moves)
}

// HandleNavigate navigates to a specific turn.
// POST /api/game/navigate
func (h *Handlers) HandleNavigate(w http.ResponseWriter, r *http.Request) {
	var req NavigateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	state, err := h.session.GetGameState()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var targetTurn int
	switch strings.ToLower(req.Action) {
	case "next":
		targetTurn = state.TurnNumber + 1
	case "prev":
		targetTurn = state.TurnNumber - 1
	case "last":
		targetTurn = -1 // special: navigate to last
	case "first":
		targetTurn = 0
	default:
		if req.Turn != nil {
			targetTurn = *req.Turn
		} else {
			writeError(w, http.StatusBadRequest, "must specify 'action' or 'turn'")
			return
		}
	}

	if req.Action == "last" {
		events, _ := h.session.GetHistory()
		targetTurn = len(events)
	}

	newState, err := h.session.NavigateToTurn(targetTurn)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, newState)
}

// HandleSetRack sets the current player's rack.
// POST /api/game/rack
func (h *Handlers) HandleSetRack(w http.ResponseWriter, r *http.Request) {
	var req RackRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	state, err := h.session.SetRack(req.Rack)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, state)
}

// HandleChallenge issues a challenge.
// POST /api/game/challenge
func (h *Handlers) HandleChallenge(w http.ResponseWriter, r *http.Request) {
	state, err := h.session.Challenge()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, state)
}

// HandleSettings changes game settings.
// POST /api/game/settings
func (h *Handlers) HandleSettings(w http.ResponseWriter, r *http.Request) {
	var req SettingsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	rule := parseChallengeRule(req.ChallengeRule)
	state, err := h.session.SetChallengeRule(rule)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, state)
}

// HandleAIPlay has the bot play a move.
// POST /api/game/aiplay
func (h *Handlers) HandleAIPlay(w http.ResponseWriter, r *http.Request) {
	result, err := h.session.AIPlay()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, result)
}

// HandleGetHistory returns the game history.
// GET /api/game/history
func (h *Handlers) HandleGetHistory(w http.ResponseWriter, r *http.Request) {
	events, err := h.session.GetHistory()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, eventsToInfo(events))
}

// HandleExport exports the game as GCG.
// POST /api/game/export
func (h *Handlers) HandleExport(w http.ResponseWriter, r *http.Request) {
	gcgStr, err := h.session.ExportGCG()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]string{"gcg": gcgStr})
}

// HandleListLexicons lists available lexicons.
// GET /api/lexicons
func (h *Handlers) HandleListLexicons(w http.ResponseWriter, r *http.Request) {
	dataPath := h.config.GetString(config.ConfigDataPath)
	strategyDir := filepath.Join(dataPath, "strategy")

	entries, err := os.ReadDir(strategyDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read strategy directory: "+err.Error())
		return
	}

	var lexicons []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != "default" {
			lexicons = append(lexicons, entry.Name())
		}
	}
	writeOK(w, lexicons)
}

// HandleWordCheck checks word validity.
// POST /api/word/check
func (h *Handlers) HandleWordCheck(w http.ResponseWriter, r *http.Request) {
	var req WordCheckRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	results := make(map[string]bool)
	for _, word := range req.Words {
		valid, err := h.session.CheckWord(word)
		if err != nil {
			results[word] = false
		} else {
			results[word] = valid
		}
	}
	writeOK(w, results)
}

// HandleSimStart starts a simulation.
// POST /api/sim/start
func (h *Handlers) HandleSimStart(w http.ResponseWriter, r *http.Request) {
	var req SimRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	err := h.session.StartSim(req.Plies, req.Threads)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]string{"status": "started"})
}

// HandleSimStop stops a running simulation.
// POST /api/sim/stop
func (h *Handlers) HandleSimStop(w http.ResponseWriter, r *http.Request) {
	h.session.StopSim()
	writeOK(w, map[string]string{"status": "stopped"})
}

// HandleSimStatus returns simulation status.
// GET /api/sim/status
func (h *Handlers) HandleSimStatus(w http.ResponseWriter, r *http.Request) {
	status, err := h.session.SimStatus()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, status)
}

// HandleEndgameStart starts an endgame solve.
// POST /api/endgame/start
func (h *Handlers) HandleEndgameStart(w http.ResponseWriter, r *http.Request) {
	var req EndgameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	err := h.session.StartEndgame(req.Plies)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]string{"status": "started"})
}

// HandleEndgameStop stops an endgame solve.
// POST /api/endgame/stop
func (h *Handlers) HandleEndgameStop(w http.ResponseWriter, r *http.Request) {
	h.session.StopEndgame()
	writeOK(w, map[string]string{"status": "stopped"})
}
