# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

Macondo is a crossword board game solver written in Go. It supports games like Scrabble, Words with Friends, and similar tile-based word games. It includes move generation, AI players, equity/leave evaluation, endgame solving, and neural network inference.

## Build and Development Commands

### Building
- `make` - Build all binaries (shell, bot, bot_shell, analyze, mlproducer, analyzer_worker)
- `make macondo_shell` - Interactive shell (bin/shell)
- `make macondo_bot` - Bot client (bin/bot)
- `make analyze` - Analysis tool (bin/analyze)
- `make analyzer_worker` - Analyzer worker (bin/analyzer-worker)
- `make clean` - Remove all binaries

### Testing
- `go test $(go list ./... | grep -v wasm)` - Run all tests (excludes WASM)
- `go test ./movegen/` - Run tests for a specific package
- `go test -run TestSpecificName ./package/` - Run a single test

Tests use two assertion libraries:
- `github.com/matryer/is` - Primary: `is := is.New(t)`, `is.NoErr(err)`, `is.Equal(a, b)`
- `github.com/stretchr/testify` - Secondary: `assert`, `require` patterns

No linter is configured in CI. CI runs `go test` and `make` on `ubuntu-latest`.

### Protobuf Generation
- `go generate` (requires `go install google.golang.org/protobuf/cmd/protoc-gen-go@latest`)
- Or directly: `protoc --go_out=gen --go_opt=paths=source_relative ./api/proto/macondo/macondo.proto`

## Architecture Overview

### Core Packages

- **`game/`** - Game state and business logic (`Game` struct). Handles tile drawing, moves, scoring, turn management. Game-agnostic — AI operates at higher levels.
- **`movegen/`** - Legal move generation using GADDAG data structure with cross-set constraints.
- **`board/`** - `GameBoard` with premium squares, tile placement, scoring, cross-set generation.
- **`move/`** / **`tinymove/`** - Full and compressed move representations.
- **`lexicon/`** - Word dictionaries in KWG format (from Andy Kurnia's Wolges). Supports TWL, CSW, etc.
- **`equity/`** - Equity calculators for different game phases: leave values, opening/endgame/preendgame evaluators.
- **`ai/`** - AI components: `bot/` (decision-making), `turnplayer/` (turn-based players), `simplesimmer/` (simulation).
- **`shell/`** - Interactive CLI with scripting support and embedded help.
- **`config/`** - Viper-based configuration. Reads from `~/.config/macondo/config.yaml`, env vars (prefix `MACONDO_`), and command-line flags.
- **`gen/`** - Generated protobuf Go code from `api/proto/macondo/macondo.proto`.
- **`gcgio/`** - GCG game notation format parser for importing/exporting games.

### Neural Network Integration

Supports two inference backends for equity evaluation:
- **ONNX Go** (default): `github.com/owulveryck/onnx-go`
- **Triton Server** (recommended for performance): Set `MACONDO_TRITON_USE_TRITON=true`. Models in `data/strategy/default/models/`.

### Entry Points (`cmd/`)

`shell`, `bot`, `bot_shell`, `analyze`, `mlproducer`, `analyzer-worker`, `eval`, `lambda`, `updater`

## Configuration

All config uses `MACONDO_` env var prefix. Key variables:

- `MACONDO_DATA_PATH` - Path to data directory (default: `./data` relative to executable)
- `MACONDO_DEFAULT_LEXICON` - Default lexicon (default: `NWL23`)
- `MACONDO_DEFAULT_LETTER_DISTRIBUTION` - Default letter distribution (default: `English`)
- `MACONDO_TRITON_USE_TRITON` - Enable Triton inference server (`true`/`false`)
- `MACONDO_TRITON_URL` - Triton server URL (default: `localhost:8001`)
- `NO_COLOR` - Disable colored output (checked directly via `os.Getenv`)

## Data Directory

- `data/letterdistributions/` - Letter distributions for various languages (English, French, Spanish, etc.)
- `data/strategy/<LEXICON>/` - Per-lexicon strategy data (KWG word graphs, leave values)
- `data/strategy/default/models/` - Neural network models (ONNX/Triton format)
