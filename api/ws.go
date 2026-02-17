package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow all origins for local dev
	},
}

// WSMessage is the message format for WebSocket communication.
type WSMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// WSResponse is sent back over the WebSocket.
type WSResponse struct {
	Type  string      `json:"type"`
	Data  interface{} `json:"data,omitempty"`
	Error string      `json:"error,omitempty"`
}

// HandleWebSocket handles WebSocket connections for long-running operations.
// WS /api/ws
func (h *Handlers) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Err(err).Msg("websocket upgrade failed")
		return
	}
	defer conn.Close()

	log.Info().Msg("websocket client connected")

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Err(err).Msg("websocket read error")
			}
			break
		}

		var msg WSMessage
		if err := json.Unmarshal(message, &msg); err != nil {
			sendWSError(conn, "parse_error", "invalid message format")
			continue
		}

		switch msg.Type {
		case "sim_start":
			h.handleWSSim(conn, msg.Data)
		case "sim_stop":
			h.session.StopSim()
			sendWSResponse(conn, WSResponse{Type: "sim_stopped"})
		case "sim_status":
			h.handleWSSimStatus(conn)
		case "endgame_start":
			h.handleWSEndgame(conn, msg.Data)
		case "endgame_stop":
			h.session.StopEndgame()
			sendWSResponse(conn, WSResponse{Type: "endgame_stopped"})
		case "ping":
			sendWSResponse(conn, WSResponse{Type: "pong"})
		default:
			sendWSError(conn, "unknown_type", "unknown message type: "+msg.Type)
		}
	}

	log.Info().Msg("websocket client disconnected")
}

func (h *Handlers) handleWSSim(conn *websocket.Conn, data json.RawMessage) {
	var req SimRequest
	if data != nil {
		if err := json.Unmarshal(data, &req); err != nil {
			sendWSError(conn, "sim_error", "invalid sim request: "+err.Error())
			return
		}
	}

	err := h.session.StartSim(req.Plies, req.Threads)
	if err != nil {
		sendWSError(conn, "sim_error", err.Error())
		return
	}
	sendWSResponse(conn, WSResponse{Type: "sim_started"})

	// Send periodic updates
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		for range ticker.C {
			status, err := h.session.SimStatus()
			if err != nil {
				return
			}
			sendWSResponse(conn, WSResponse{Type: "sim_update", Data: status})
			if !status.IsRunning {
				sendWSResponse(conn, WSResponse{Type: "sim_complete", Data: status})
				return
			}
		}
	}()
}

func (h *Handlers) handleWSSimStatus(conn *websocket.Conn) {
	status, err := h.session.SimStatus()
	if err != nil {
		sendWSError(conn, "sim_error", err.Error())
		return
	}
	sendWSResponse(conn, WSResponse{Type: "sim_status", Data: status})
}

func (h *Handlers) handleWSEndgame(conn *websocket.Conn, data json.RawMessage) {
	var req EndgameRequest
	if data != nil {
		if err := json.Unmarshal(data, &req); err != nil {
			sendWSError(conn, "endgame_error", "invalid endgame request: "+err.Error())
			return
		}
	}

	err := h.session.StartEndgame(req.Plies)
	if err != nil {
		sendWSError(conn, "endgame_error", err.Error())
		return
	}
	sendWSResponse(conn, WSResponse{Type: "endgame_started"})
}

func sendWSResponse(conn *websocket.Conn, resp WSResponse) {
	data, err := json.Marshal(resp)
	if err != nil {
		log.Err(err).Msg("ws marshal error")
		return
	}
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Err(err).Msg("ws write error")
	}
}

func sendWSError(conn *websocket.Conn, errType, errMsg string) {
	sendWSResponse(conn, WSResponse{Type: errType, Error: errMsg})
}
