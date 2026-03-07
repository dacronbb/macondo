package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/domino14/word-golib/kwg"
	"github.com/domino14/word-golib/tilemapping"
	"github.com/rs/zerolog/log"

	"github.com/domino14/macondo/ai/bot"
	"github.com/domino14/macondo/board"
	"github.com/domino14/macondo/cgp"
	"github.com/domino14/macondo/config"
	"github.com/domino14/macondo/endgame/negamax"
	"github.com/domino14/macondo/equity"
	"github.com/domino14/macondo/game"
	"github.com/domino14/macondo/gcgio"
	pb "github.com/domino14/macondo/gen/api/proto/macondo"
	"github.com/domino14/macondo/montecarlo"
	"github.com/domino14/macondo/move"
	"github.com/domino14/macondo/movegen"
	"github.com/domino14/macondo/turnplayer"

	"lukechampine.com/frand"
)

// GameSession holds all state for a single game, analogous to ShellController.
type GameSession struct {
	mu     sync.Mutex
	config *config.Config

	game       *bot.BotTurnPlayer
	simmer     *montecarlo.Simmer
	gen        movegen.MoveGenerator
	backupGen  movegen.MoveGenerator
	curPlayList []*move.Move
	curTurnNum int

	endgameSolver *negamax.Solver
	endgameCtx    context.Context
	endgameCancel context.CancelFunc

	simCtx    context.Context
	simCancel context.CancelFunc

	elitebot *bot.BotTurnPlayer
}

// NewGameSession creates a new session with the given config.
func NewGameSession(cfg *config.Config) *GameSession {
	return &GameSession{
		config: cfg,
	}
}

// NewGame creates a new game with the given options.
func (s *GameSession) NewGame(lexiconName, letterDist, boardLayout string, challengeRule pb.ChallengeRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if lexiconName == "" {
		lexiconName = s.config.GetString(config.ConfigDefaultLexicon)
	}
	if letterDist == "" {
		letterDist = s.config.GetString(config.ConfigDefaultLetterDistribution)
	}
	if boardLayout == "" {
		boardLayout = s.config.GetString(config.ConfigDefaultBoardLayout)
	}

	players := []*pb.PlayerInfo{
		{Nickname: "CBB", RealName: "CBB"},
		{Nickname: "maCATdo", RealName: "maCATdo"},
	}
	if frand.Intn(2) == 1 {
		players[0], players[1] = players[1], players[0]
	}

	opts := turnplayer.GameOptions{
		Lexicon:         &turnplayer.Lexicon{Name: lexiconName, Distribution: letterDist},
		ChallengeRule:   challengeRule,
		BoardLayoutName: boardLayout,
	}

	leavesFile := ""
	if boardLayout == board.SuperCrosswordGameLayout {
		leavesFile = "super-leaves.klv2"
	}
	conf := &bot.BotConfig{Config: *s.config, LeavesFile: leavesFile}

	g, err := bot.NewBotTurnPlayer(conf, &opts, players, pb.BotRequest_HASTY_BOT)
	if err != nil {
		return err
	}
	s.game = g
	s.curTurnNum = 0
	return s.initGameDataStructures()
}

// LoadCGP loads a game from a CGP string.
func (s *GameSession) LoadCGP(cgpStr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	parsed, err := cgp.ParseCGP(s.config, cgpStr)
	if err != nil {
		return err
	}
	lexicon := parsed.History().Lexicon
	if lexicon == "" {
		lexicon = s.config.GetString(config.ConfigDefaultLexicon)
	}

	leavesFile := ""
	if parsed.History().BoardLayout == board.SuperCrosswordGameLayout {
		leavesFile = "super-leaves.klv2"
	}

	conf := &bot.BotConfig{Config: *s.config, LeavesFile: leavesFile}
	s.game, err = bot.NewBotTurnPlayerFromGame(parsed.Game, conf, pb.BotRequest_HASTY_BOT)
	if err != nil {
		return err
	}
	s.game.SetBackupMode(game.InteractiveGameplayMode)
	s.game.SetStateStackLength(1)
	s.game.SetChallengeRule(pb.ChallengeRule_DOUBLE)
	s.game.RecalculateBoard()
	s.curTurnNum = 0
	return s.initGameDataStructures()
}

// LoadGCG loads a game from a GCG string.
func (s *GameSession) LoadGCG(gcgContent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	history, err := gcgio.ParseGCGFromReader(s.config, strings.NewReader(gcgContent))
	if err != nil {
		return err
	}
	return s.loadFromHistory(history)
}

// LoadWoogles loads a game from a Woogles game ID.
func (s *GameSession) LoadWoogles(gameID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	history, err := s.loadWooglesHistory(gameID)
	if err != nil {
		return err
	}
	return s.loadFromHistory(history)
}

func (s *GameSession) loadWooglesHistory(gameID string) (*pb.GameHistory, error) {
	path := "https://woogles.io/api/game_service.GameMetadataService/GetGCG"
	reader := strings.NewReader(`{"gameId": "` + gameID + `"}`)
	resp, err := http.Post(path, "application/json", reader)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	type gcgstruct struct {
		Gcg string `json:"gcg"`
	}
	var gcgObj gcgstruct
	err = json.Unmarshal(body, &gcgObj)
	if err != nil {
		return nil, err
	}
	if gcgObj.Gcg == "" {
		return nil, errors.New("empty GCG returned from woogles")
	}
	return gcgio.ParseGCGFromReader(s.config, strings.NewReader(gcgObj.Gcg))
}

func (s *GameSession) loadFromHistory(history *pb.GameHistory) error {
	lexicon := history.Lexicon
	if lexicon == "" {
		lexicon = s.config.GetString(config.ConfigDefaultLexicon)
	}
	boardLayout, ldName, variant := game.HistoryToVariant(history)
	rules, err := game.NewBasicGameRules(s.config, lexicon, boardLayout, ldName, game.CrossScoreAndSet, variant)
	if err != nil {
		return err
	}
	g, err := game.NewFromHistory(history, rules, 0)
	if err != nil {
		return err
	}

	leavesFile := ""
	if strings.HasSuffix(ldName, "_super") {
		leavesFile = "super-leaves.klv2"
	}

	conf := &bot.BotConfig{Config: *s.config, LeavesFile: leavesFile}
	s.game, err = bot.NewBotTurnPlayerFromGame(g, conf, pb.BotRequest_HASTY_BOT)
	if err != nil {
		return err
	}
	s.game.SetBackupMode(game.InteractiveGameplayMode)
	s.game.SetStateStackLength(1)
	s.game.SetChallengeRule(pb.ChallengeRule_DOUBLE)
	s.curTurnNum = 0
	return s.initGameDataStructures()
}

func (s *GameSession) initGameDataStructures() error {
	if s.simmer != nil {
		s.simmer.CleanupTempFile()
	}
	s.simmer = &montecarlo.Simmer{}

	c, err := equity.NewCombinedStaticCalculator(
		s.game.LexiconName(), s.config, "", equity.PEGAdjustmentFilename)
	if err != nil {
		return err
	}
	s.simmer.Init(s.game.Game, []equity.EquityCalculator{c}, c, s.config)
	s.gen = s.game.MoveGenerator()

	gd, err := kwg.GetKWG(s.config.WGLConfig(), s.game.LexiconName())
	if err != nil {
		return err
	}
	s.backupGen = movegen.NewGordonGenerator(gd, s.game.Board(), s.game.Bag().LetterDistribution())

	// Initialize elite bot for AI play
	leavesFile := ""
	if s.game.Board().Dim() == 21 {
		leavesFile = "super-leaves.klv2"
	}
	conf := &bot.BotConfig{Config: *s.config, MinSimPlies: 5, LeavesFile: leavesFile}
	tp, err := bot.NewBotTurnPlayerFromGame(s.game.Game, conf, pb.BotRequest_BotCode(pb.BotRequest_SIMMING_BOT))
	if err != nil {
		return err
	}
	tp.SetBackupMode(game.InteractiveGameplayMode)
	tp.SetStateStackLength(1)
	s.elitebot = tp

	s.curPlayList = nil
	return nil
}

// HasGame returns true if a game is loaded.
func (s *GameSession) HasGame() bool {
	return s.game != nil
}

// IsPlaying returns true if the game is in progress (not over).
func (s *GameSession) IsPlaying() bool {
	return s.game != nil && s.game.IsPlaying()
}

// IsSolving returns true if the engine is busy with sim/endgame.
func (s *GameSession) IsSolving() bool {
	return (s.endgameSolver != nil && s.endgameSolver.IsSolving()) ||
		(s.simmer != nil && s.simmer.IsSimming())
}

// GetGameState returns a JSON-serializable representation of the current state.
func (s *GameSession) GetGameState() (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	return s.buildGameState(), nil
}

func (s *GameSession) buildGameState() *GameState {
	g := s.game
	b := g.Board()
	dim := b.Dim()
	alph := g.Alphabet()

	boardTiles := make([][]string, dim)
	for r := 0; r < dim; r++ {
		boardTiles[r] = make([]string, dim)
		for c := 0; c < dim; c++ {
			ml := b.GetLetter(r, c)
			if ml == 0 && !b.HasLetter(r, c) {
				boardTiles[r][c] = ""
			} else {
				boardTiles[r][c] = ml.UserVisible(alph, ml.IsBlanked())
			}
		}
	}

	playerNames := make([]string, g.NumPlayers())
	scores := make([]int, g.NumPlayers())
	for i := 0; i < g.NumPlayers(); i++ {
		playerNames[i] = g.History().Players[i].Nickname
		scores[i] = g.PointsFor(i)
	}

	// Always return the human player's rack (not the bot's)
	humanIdx := 0
	for i := 0; i < g.NumPlayers(); i++ {
		if g.History().Players[i].Nickname != "maCATdo" {
			humanIdx = i
			break
		}
	}
	rack := g.RackLettersFor(humanIdx)

	var lastMove string
	events := g.History().Events
	if len(events) > 0 && s.curTurnNum > 0 {
		lastEvt := events[s.curTurnNum-1]
		lastMove = formatEvent(lastEvt)
	}

	return &GameState{
		Board:          boardTiles,
		Rack:           rack,
		Scores:         scores,
		PlayerNames:    playerNames,
		OnTurn:         g.PlayerOnTurn(),
		TurnNumber:     s.curTurnNum,
		BagCount:       g.Bag().TilesRemaining(),
		PlayState:      g.Playing().String(),
		LastMove:       lastMove,
		ScorelessTurns: g.ScorelessTurns(),
		Lexicon:        g.LexiconName(),
		ChallengeRule:  challengeRuleName(g.History().ChallengeRule),
	}
}

func formatEvent(evt *pb.GameEvent) string {
	switch evt.Type {
	case pb.GameEvent_TILE_PLACEMENT_MOVE:
		return evt.Position + " " + evt.PlayedTiles + " (" + itoa(int(evt.Score)) + ")"
	case pb.GameEvent_EXCHANGE:
		return "exch " + evt.Exchanged
	case pb.GameEvent_PASS:
		return "pass"
	case pb.GameEvent_CHALLENGE_BONUS:
		return "challenge bonus (" + itoa(int(evt.Score)) + ")"
	case pb.GameEvent_PHONY_TILES_RETURNED:
		return "phony returned"
	default:
		return evt.Type.String()
	}
}

// GenerateMoves generates the top N moves for the current position.
func (s *GameSession) GenerateMoves(numPlays int) ([]MoveInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	if s.IsSolving() {
		return nil, errors.New("engine is busy")
	}
	if numPlays <= 0 {
		numPlays = 15
	}

	s.curPlayList = s.game.GenerateMoves(numPlays)
	return s.movesToInfo(), nil
}

func (s *GameSession) movesToInfo() []MoveInfo {
	moves := make([]MoveInfo, len(s.curPlayList))
	for i, m := range s.curPlayList {
		info := MoveInfo{
			Index:  i + 1,
			Score:  m.Score(),
			Equity: m.Equity(),
			Leave:  m.LeaveString(),
		}
		switch m.Action() {
		case move.MoveTypePlay:
			info.Action = "play"
			info.Coords = m.BoardCoords()
			info.Tiles = m.TilesString()
			info.TilesPlayed = m.TilesPlayed()
		case move.MoveTypeExchange:
			info.Action = "exchange"
			info.Tiles = m.TilesStringExchange()
		case move.MoveTypePass:
			info.Action = "pass"
		}
		moves[i] = info
	}
	return moves
}

// autoChallenge checks if the last play formed any invalid words and, if so,
// automatically issues a challenge on behalf of the AI opponent.
// Must be called while holding s.mu and only after a tile placement move.
// Returns (challenged bool, resultState, error).
func (s *GameSession) autoChallenge() (bool, *GameState, error) {
	rule := s.game.History().ChallengeRule
	if rule == pb.ChallengeRule_VOID {
		return false, nil, nil
	}
	words := s.game.LastWordsFormed()
	if len(words) == 0 {
		return false, nil, nil
	}
	// Use the game's own ValidateWords (same logic as ChallengeEvent internally)
	err := s.game.ValidateWords(s.game.Lexicon(), words)
	if err == nil {
		// All words are valid — no challenge
		return false, nil, nil
	}
	// Words are invalid — AI challenges
	playerID := s.game.PlayerOnTurn()
	m, err := s.game.NewChallengeMove(playerID)
	if err != nil {
		return false, nil, err
	}
	err = s.game.PlayMove(m, true, 0)
	if err != nil {
		return false, nil, err
	}
	s.curTurnNum = s.game.Turn()
	s.curPlayList = nil
	state := s.buildGameState()
	state.PhonyChallenged = true
	return true, state, nil
}

// ScoreMove returns the score of a placement move without playing it.
func (s *GameSession) ScoreMove(coords, tiles string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return 0, errors.New("no game loaded")
	}

	playerID := s.game.PlayerOnTurn()
	rack := s.game.RackLettersFor(playerID)
	m, err := s.game.CreateAndScorePlacementMove(coords, tiles, rack, false)
	if err != nil {
		return 0, err
	}
	return m.Score(), nil
}

// PlayMove plays a move: either a placement (coords+tiles), exchange, or pass.
func (s *GameSession) PlayMove(coords, tiles string, isPass, isExchange bool) (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	if s.IsSolving() {
		return nil, errors.New("engine is busy")
	}

	playerID := s.game.PlayerOnTurn()
	var m *move.Move
	var err error

	switch {
	case isPass:
		m, err = s.game.NewPassMove(playerID)
	case isExchange:
		m, err = s.game.NewExchangeMove(playerID, tiles)
	default:
		m, err = s.game.NewPlacementMove(playerID, coords, tiles, false)
	}
	if err != nil {
		return nil, err
	}

	isTilePlacement := !isPass && !isExchange

	err = s.game.PlayMove(m, true, 0)
	if err != nil {
		return nil, err
	}
	s.curTurnNum = s.game.Turn()
	s.curPlayList = nil
	s.simmer.Reset()

	if isTilePlacement {
		challenged, state, err := s.autoChallenge()
		if err != nil {
			return nil, err
		}
		if challenged {
			return state, nil
		}
	}

	return s.buildGameState(), nil
}

// PlayMoveFromList plays a move from the generated move list by index (1-based).
func (s *GameSession) PlayMoveFromList(idx int) (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	if idx < 1 || idx > len(s.curPlayList) {
		return nil, errors.New("move index out of range")
	}

	m := s.curPlayList[idx-1]
	isTilePlacement := m.Action() == move.MoveTypePlay

	err := s.game.PlayMove(m, true, 0)
	if err != nil {
		return nil, err
	}
	s.curTurnNum = s.game.Turn()
	s.curPlayList = nil
	s.simmer.Reset()

	if isTilePlacement {
		challenged, state, err := s.autoChallenge()
		if err != nil {
			return nil, err
		}
		if challenged {
			return state, nil
		}
	}

	return s.buildGameState(), nil
}

// SetRack sets the current player's rack.
func (s *GameSession) SetRack(rack string) (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	err := s.game.SetCurrentRack(strings.ToUpper(rack))
	if err != nil {
		return nil, err
	}
	return s.buildGameState(), nil
}

// NavigateToTurn navigates the game to a specific turn number.
func (s *GameSession) NavigateToTurn(turnNum int) (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	if s.IsSolving() {
		return nil, errors.New("engine is busy")
	}

	err := s.game.PlayToTurn(turnNum)
	if err != nil {
		return nil, err
	}
	s.curPlayList = nil
	s.simmer.Reset()
	s.curTurnNum = s.game.Turn()
	return s.buildGameState(), nil
}

// AIPlay has the bot play its best move.
func (s *GameSession) AIPlay() (*AIPlayResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	if !s.game.IsPlaying() {
		return nil, errors.New("game is over")
	}
	if s.IsSolving() {
		return nil, errors.New("engine is busy")
	}

	// Use a hasty play (top equity move) for responsiveness.
	s.curPlayList = s.game.GenerateMoves(15)
	if len(s.curPlayList) == 0 {
		return nil, errors.New("no moves generated")
	}
	m := s.curPlayList[0]

	err := s.game.PlayMove(m, true, 0)
	if err != nil {
		return nil, err
	}
	s.curTurnNum = s.game.Turn()

	moveDesc := m.ShortDescription()
	state := s.buildGameState()
	s.curPlayList = nil
	s.simmer.Reset()

	return &AIPlayResult{
		Move:  moveDesc,
		Score: m.Score(),
		State: state,
	}, nil
}

// GetHistory returns the game event history.
func (s *GameSession) GetHistory() ([]*pb.GameEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	return s.game.History().Events, nil
}

// ExportGCG exports the current game as a GCG string.
func (s *GameSession) ExportGCG() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return "", errors.New("no game loaded")
	}
	return gcgio.GameHistoryToGCG(s.game.History(), true)
}

// SetChallengeRule changes the challenge rule for the current game.
func (s *GameSession) SetChallengeRule(rule pb.ChallengeRule) (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	s.game.SetChallengeRule(rule)
	return s.buildGameState(), nil
}

// CheckWord checks if a word is valid in the current lexicon.
func (s *GameSession) CheckWord(word string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return false, errors.New("no game loaded")
	}

	alph := s.game.Alphabet()
	mw, err := tilemapping.ToMachineWord(strings.ToUpper(word), alph)
	if err != nil {
		return false, err
	}
	return s.game.Lexicon().HasWord(mw), nil
}

// Challenge issues a challenge against the last play.
func (s *GameSession) Challenge() (*GameState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return nil, errors.New("no game loaded")
	}
	playerID := s.game.PlayerOnTurn()
	m, err := s.game.NewChallengeMove(playerID)
	if err != nil {
		return nil, err
	}
	err = s.game.PlayMove(m, true, 0)
	if err != nil {
		return nil, err
	}
	s.curTurnNum = s.game.Turn()
	s.curPlayList = nil
	return s.buildGameState(), nil
}

// StartSim starts a Monte Carlo simulation on the current move list.
func (s *GameSession) StartSim(plies, threads int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return errors.New("no game loaded")
	}
	if len(s.curPlayList) == 0 {
		return errors.New("please generate moves first")
	}
	if s.simmer.IsSimming() {
		return errors.New("simulation already running")
	}

	if threads <= 0 {
		threads = runtime.NumCPU()
	}
	if plies <= 0 {
		plies = 2
	}

	s.simmer.SetThreads(threads)
	err := s.simmer.PrepareSim(plies, s.curPlayList)
	if err != nil {
		return err
	}
	s.simmer.SetStoppingCondition(montecarlo.StopNone)

	s.simCtx, s.simCancel = context.WithCancel(context.Background())
	go func() {
		err := s.simmer.Simulate(s.simCtx)
		if err != nil {
			log.Err(err).Msg("simulation error")
		}
	}()
	return nil
}

// StopSim stops the running simulation.
func (s *GameSession) StopSim() {
	if s.simCancel != nil {
		s.simCancel()
	}
}

// SimStatus returns the current simulation status.
func (s *GameSession) SimStatus() (*SimStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.simmer == nil {
		return nil, errors.New("no simmer initialized")
	}
	return &SimStatus{
		IsRunning:  s.simmer.IsSimming(),
		Iterations: s.simmer.Iterations(),
	}, nil
}

// StartEndgame starts an endgame solve.
func (s *GameSession) StartEndgame(plies int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.game == nil {
		return errors.New("no game loaded")
	}
	if s.IsSolving() {
		return errors.New("engine is busy")
	}
	if plies <= 0 {
		plies = 4
	}

	s.endgameSolver = new(negamax.Solver)
	err := s.endgameSolver.Init(s.backupGen, s.game.Game)
	if err != nil {
		return err
	}
	s.endgameSolver.SetThreads(max(1, runtime.NumCPU()))

	s.endgameCtx, s.endgameCancel = context.WithTimeout(context.Background(), 5*time.Minute)
	go func() {
		val, seq, err := s.endgameSolver.Solve(s.endgameCtx, plies)
		if err != nil {
			log.Err(err).Msg("endgame error")
			return
		}
		log.Info().Int16("value", val).Int("seq_len", len(seq)).Msg("endgame complete")
	}()
	return nil
}

// StopEndgame stops the running endgame solve.
func (s *GameSession) StopEndgame() {
	if s.endgameCancel != nil {
		s.endgameCancel()
	}
}

// Cleanup releases resources.
func (s *GameSession) Cleanup() {
	s.StopSim()
	s.StopEndgame()
	if s.simmer != nil {
		s.simmer.CleanupTempFile()
	}
}
