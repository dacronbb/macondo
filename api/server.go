package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/domino14/macondo/config"
)

// Server is the HTTP API server.
type Server struct {
	httpServer *http.Server
	handlers   *Handlers
}

// NewServer creates a new API server on the given port.
func NewServer(cfg *config.Config, port int) *Server {
	h := NewHandlers(cfg)
	mux := http.NewServeMux()

	// Game endpoints
	mux.HandleFunc("POST /api/game/new", h.HandleNewGame)
	mux.HandleFunc("POST /api/game/load", h.HandleLoadGame)
	mux.HandleFunc("GET /api/game/state", h.HandleGetState)
	mux.HandleFunc("POST /api/game/move", h.HandlePlayMove)
	mux.HandleFunc("POST /api/game/score", h.HandleScoreMove)
	mux.HandleFunc("POST /api/game/generate", h.HandleGenerate)
	mux.HandleFunc("POST /api/game/navigate", h.HandleNavigate)
	mux.HandleFunc("POST /api/game/rack", h.HandleSetRack)
	mux.HandleFunc("POST /api/game/challenge", h.HandleChallenge)
	mux.HandleFunc("POST /api/game/settings", h.HandleSettings)
	mux.HandleFunc("POST /api/game/aiplay", h.HandleAIPlay)
	mux.HandleFunc("GET /api/game/history", h.HandleGetHistory)
	mux.HandleFunc("POST /api/game/export", h.HandleExport)

	// Utility endpoints
	mux.HandleFunc("GET /api/lexicons", h.HandleListLexicons)
	mux.HandleFunc("POST /api/word/check", h.HandleWordCheck)

	// Simulation endpoints
	mux.HandleFunc("POST /api/sim/start", h.HandleSimStart)
	mux.HandleFunc("POST /api/sim/stop", h.HandleSimStop)
	mux.HandleFunc("GET /api/sim/status", h.HandleSimStatus)

	// Endgame endpoints
	mux.HandleFunc("POST /api/endgame/start", h.HandleEndgameStart)
	mux.HandleFunc("POST /api/endgame/stop", h.HandleEndgameStop)

	// WebSocket
	mux.HandleFunc("/api/ws", h.HandleWebSocket)

	return &Server{
		httpServer: &http.Server{
			Addr:         fmt.Sprintf(":%d", port),
			Handler:      corsMiddleware(mux),
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 60 * time.Second,
			IdleTimeout:  120 * time.Second,
		},
		handlers: h,
	}
}

// Start begins listening. Blocks until the server is shut down.
func (s *Server) Start() error {
	log.Info().Str("addr", s.httpServer.Addr).Msg("starting API server")
	return s.httpServer.ListenAndServe()
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.handlers.session.Cleanup()
	return s.httpServer.Shutdown(ctx)
}

// corsMiddleware adds CORS headers for local development.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}
