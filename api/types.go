package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	pb "github.com/domino14/macondo/gen/api/proto/macondo"
)

// APIResponse wraps all API responses.
type APIResponse struct {
	OK    bool        `json:"ok"`
	Data  interface{} `json:"data,omitempty"`
	Error string      `json:"error,omitempty"`
}

// GameState is the JSON representation of the current game position.
type GameState struct {
	Board          [][]string `json:"board"`
	Rack           string     `json:"rack"`
	Scores         []int      `json:"scores"`
	PlayerNames    []string   `json:"playerNames"`
	OnTurn         int        `json:"onTurn"`
	TurnNumber     int        `json:"turnNumber"`
	BagCount       int        `json:"bagCount"`
	PlayState      string     `json:"playState"`
	LastMove       string     `json:"lastMove"`
	ScorelessTurns int        `json:"scorelessTurns"`
	Lexicon         string     `json:"lexicon"`
	ChallengeRule   string     `json:"challengeRule"`
	PhonyChallenged bool       `json:"phonyChallenged,omitempty"`
}

// MoveInfo is the JSON representation of a generated move.
type MoveInfo struct {
	Index       int     `json:"index"`
	Action      string  `json:"action"`
	Coords      string  `json:"coords,omitempty"`
	Tiles       string  `json:"tiles,omitempty"`
	Score       int     `json:"score"`
	Equity      float64 `json:"equity"`
	Leave       string  `json:"leave"`
	TilesPlayed int     `json:"tilesPlayed,omitempty"`
}

// AIPlayResult is the JSON representation of an AI play.
type AIPlayResult struct {
	Move  string     `json:"move"`
	Score int        `json:"score"`
	State *GameState `json:"state"`
}

// SimStatus is the JSON representation of a simulation's status.
type SimStatus struct {
	IsRunning  bool `json:"isRunning"`
	Iterations int  `json:"iterations"`
}

// EventInfo is the JSON representation of a game event.
type EventInfo struct {
	Turn        int    `json:"turn"`
	PlayerIndex int    `json:"playerIndex"`
	Type        string `json:"type"`
	Position    string `json:"position,omitempty"`
	PlayedTiles string `json:"playedTiles,omitempty"`
	Score       int    `json:"score"`
	Cumulative  int    `json:"cumulative"`
	Rack        string `json:"rack,omitempty"`
	Exchanged   string `json:"exchanged,omitempty"`
	IsBingo        bool     `json:"isBingo,omitempty"`
	Note           string   `json:"note,omitempty"`
	WordsFormed    []string `json:"wordsFormed,omitempty"`
	EndRackPoints  int      `json:"endRackPoints,omitempty"`
	LostScore      int      `json:"lostScore,omitempty"`
}

// Request types

type NewGameRequest struct {
	Lexicon       string `json:"lexicon"`
	LetterDist    string `json:"letterDist"`
	BoardLayout   string `json:"boardLayout"`
	ChallengeRule string `json:"challengeRule"`
}

type LoadRequest struct {
	Source   string `json:"source"` // "cgp", "gcg", "woogles"
	Content string `json:"content"`
	GameID  string `json:"gameId"`
}

type MoveRequest struct {
	Coords     string `json:"coords"`
	Tiles      string `json:"tiles"`
	IsPass     bool   `json:"isPass"`
	IsExchange bool   `json:"isExchange"`
	MoveIndex  int    `json:"moveIndex"` // play from generated list (1-based)
}

type GenerateRequest struct {
	NumPlays int `json:"numPlays"`
}

type NavigateRequest struct {
	Turn     *int   `json:"turn"`
	Action   string `json:"action"` // "next", "prev", "last", "first", or empty (use turn)
}

type RackRequest struct {
	Rack string `json:"rack"`
}

type WordCheckRequest struct {
	Words []string `json:"words"`
}

type SimRequest struct {
	Plies   int `json:"plies"`
	Threads int `json:"threads"`
}

type EndgameRequest struct {
	Plies int `json:"plies"`
}

type SettingsRequest struct {
	ChallengeRule string `json:"challengeRule"`
}

// Helper functions

func itoa(i int) string {
	return strconv.Itoa(i)
}

func challengeRuleName(r pb.ChallengeRule) string {
	switch r {
	case pb.ChallengeRule_VOID:
		return "VOID"
	case pb.ChallengeRule_SINGLE:
		return "SINGLE"
	case pb.ChallengeRule_DOUBLE:
		return "DOUBLE"
	case pb.ChallengeRule_FIVE_POINT:
		return "FIVE_POINT"
	case pb.ChallengeRule_TEN_POINT:
		return "TEN_POINT"
	case pb.ChallengeRule_TRIPLE:
		return "TRIPLE"
	default:
		return "DOUBLE"
	}
}

func parseChallengeRule(s string) pb.ChallengeRule {
	switch strings.ToUpper(s) {
	case "VOID":
		return pb.ChallengeRule_VOID
	case "SINGLE":
		return pb.ChallengeRule_SINGLE
	case "DOUBLE", "":
		return pb.ChallengeRule_DOUBLE
	case "FIVE_POINT", "5PT":
		return pb.ChallengeRule_FIVE_POINT
	case "TEN_POINT", "10PT":
		return pb.ChallengeRule_TEN_POINT
	case "TRIPLE":
		return pb.ChallengeRule_TRIPLE
	default:
		return pb.ChallengeRule_DOUBLE
	}
}

func eventsToInfo(events []*pb.GameEvent) []EventInfo {
	infos := make([]EventInfo, len(events))
	for i, evt := range events {
		infos[i] = EventInfo{
			Turn:          i,
			PlayerIndex:   int(evt.PlayerIndex),
			Type:          evt.Type.String(),
			Position:      evt.Position,
			PlayedTiles:   evt.PlayedTiles,
			Score:         int(evt.Score),
			Cumulative:    int(evt.Cumulative),
			Rack:          evt.Rack,
			Exchanged:     evt.Exchanged,
			IsBingo:       evt.IsBingo,
			Note:          evt.Note,
			WordsFormed:   evt.WordsFormed,
			EndRackPoints: int(evt.EndRackPoints),
			LostScore:     int(evt.LostScore),
		}
	}
	return infos
}

func writeJSON(w http.ResponseWriter, status int, resp APIResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(resp)
}

func writeOK(w http.ResponseWriter, data interface{}) {
	writeJSON(w, http.StatusOK, APIResponse{OK: true, Data: data})
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, APIResponse{OK: false, Error: msg})
}

func decodeJSON(r *http.Request, v interface{}) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return nil // allow empty body
	}
	return json.Unmarshal(body, v)
}

