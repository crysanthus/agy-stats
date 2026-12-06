# GEMINI.md — Project Instructions for `agy-stats`

This file provides repository context, architectural invariants, and verification rules for Gemini / Antigravity agents working on **agy-stats**.

## Overview

`agy-stats` is a standalone, single-binary Go application that monitors local Google Antigravity telemetry under `~/.gemini/antigravity` (or `--data-dir`) and serves an embedded live web dashboard over HTTP + Server-Sent Events (SSE).

## Directory Layout

- `cmd/agy-stats/main.go` — CLI entrypoint (`--data-dir`, `--addr`, `--pricing-file`, `--once`, `--open`, `--auto-exit`, `--exit-grace`) and graceful shutdown.
- `internal/pricing/pricing.go` — Built-in per-1M-token USD pricing catalog, model family normalization, cache savings math, and `--pricing-file` override loader.
- `internal/model/types.go` — In-memory and JSON API structs (`TokenTotals`, `CostTotals`, `StepRecord`, `ConversationSummary`, `ToolStat`, `LiveSnapshot`, response DTOs).
- `internal/store/store.go` — Read-only SQLite reader (`conversation_summaries.db`), incremental byte-offset `transcript.jsonl` tailer, aggregations, and SSE subscriber pub/sub.
- `internal/store/store_test.go` — Unit tests for partial-line tailing, >64 KB lines, truncation resets, `NextFreshDelta` attribution, and subagent rollups.
- `internal/watcher/watcher.go` — `fsnotify` watcher with 250 ms debouncing and a 2-second reconciliation ticker.
- `internal/server/server.go` — Go 1.22+ `http.ServeMux` API + `/api/events` SSE handler.
- `internal/web/web.go` & `internal/web/static/{index.html,styles.css,app.js,logo.svg,favicon.svg,favicon.ico}` — Embedded zero-dependency web dashboard, logo, and favicons.
- `Makefile` & `scripts/build.sh` — Cross-platform build scripts for Linux, Windows, and macOS.

## Critical Invariants (Do Not Break)

1. **Read-only SQLite access:** Always open `conversation_summaries.db` with `mode=ro&_pragma=busy_timeout(2000)` via `modernc.org/sqlite` (`CGO_ENABLED=0`). Never write to or lock Antigravity's database.
2. **Large JSONL lines:** `transcript.jsonl` lines frequently exceed 64 KB (`content` / `thinking` fields). Always use `bufio.Reader.ReadBytes('\n')` — never `bufio.Scanner`.
3. **Partial-line safety during live tailing:** When `ReadBytes('\n')` returns `io.EOF` without a trailing `\n`, do **not** advance `offset` past that incomplete line; wait for the next flush.
4. **Memory discipline:** Drop full `content` and `thinking` text during startup/tailing. Retain only step metadata, token counts, tool names, truncated error messages (<= 200 chars), and short `<= 110`-char previews for `USER_INPUT`, `SYSTEM_MESSAGE`, and `CHECKPOINT`. Full step payloads (`transcript_full.jsonl`) are read lazily on demand via `Store.GetStepDetail` (always validating `convID` against `s.convs`).
5. **Frontend Web Standards:**
   - Keep zero external runtime JS/CSS dependencies so the binary works completely offline.
   - Maintain `color-scheme: light dark` on `:root` with `@media (prefers-color-scheme: dark)` + `@supports (color: light-dark(...))` fallbacks. Never animate `scrollbar-color`.
   - Sortable tables use `<button type="button" commandfor="..." command="--sort">` inside `<th scope="col">`, feature-detect `commandForElement` before attaching a fallback `click` handler, and move existing `<tr>` nodes in-place (`moveBefore` / `appendChild`) without rebuilding `<tbody>`.
   - Modal `<dialog>` uses `showModal()` and `closedby="any"` with a `!('closedBy' in HTMLDialogElement.prototype)` backdrop click fallback.

## Build & Verification Commands

```bash
# Run tests
go test -v ./...

# Build current platform
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o agy-stats ./cmd/agy-stats

# Cross-compile Linux, Windows, macOS
make build-all
# or
./scripts/build.sh
```
