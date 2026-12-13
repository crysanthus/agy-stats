# GEMINI.md — Project Instructions for `agy-stats`

This file provides repository context, architectural invariants, and verification rules for Gemini / Antigravity agents working on **agy-stats**.

## Overview

`agy-stats` is a standalone, single-binary Go application that monitors local Google Antigravity telemetry under `~/.gemini/antigravity` (or `--data-dir`) and serves an embedded live web dashboard over HTTP + Server-Sent Events (SSE).

## Directory Layout

- `cmd/agy-stats/main.go` & `cmd/agy-stats/main_test.go` — CLI entrypoint (`--data-dir`, `--addr`, `--pricing-file`, `--once`, `--open`, `--auto-exit`, `--exit-grace`), graceful shutdown, and CLI helper tests.
- `internal/pricing/pricing.go` & `internal/pricing/pricing_test.go` — Built-in per-1M-token USD pricing catalog, model family normalization, cache savings math, `--pricing-file` override loader, and pricing unit tests.
- `internal/model/types.go` — In-memory and JSON API structs (`TokenTotals`, `CostTotals`, `StepRecord`, `ConversationSummary`, `ToolStat`, `LiveSnapshot`, response DTOs).
- `internal/store/store.go` — Read-only SQLite reader (`conversation_summaries.db`), incremental byte-offset `transcript.jsonl` tailer, aggregations, and SSE subscriber pub/sub.
- `internal/store/store_test.go` — Unit tests for partial-line tailing, >64 KB lines, truncation resets, `NextFreshDelta` attribution, and subagent rollups.
- `internal/watcher/watcher.go` — `fsnotify` watcher with 250 ms debouncing and a 2-second reconciliation ticker.
- `internal/server/server.go` & `internal/server/server_test.go` — Go 1.22+ `http.ServeMux` API, `/api/events` SSE stream (`retry: 1500`, 25s `event: ping`), `POST /api/client/close`, and per-tab (`clientId`) auto-exit lifecycle tests.
- `internal/web/web.go` & `internal/web/static/{index.html,styles.css,app.js,logo.svg,favicon.svg,favicon.ico}` — Embedded zero-dependency web dashboard, logo, and favicons.
- `Makefile` & `scripts/build.sh` — Cross-platform build scripts for Linux, Windows, and macOS.

## Critical Invariants (Do Not Break)

1. **Read-only SQLite access:** Always open `conversation_summaries.db` with `mode=ro&_pragma=busy_timeout(2000)` via `modernc.org/sqlite` (`CGO_ENABLED=0`). Never write to or lock Antigravity's database.
2. **Large JSONL lines:** `transcript.jsonl` lines frequently exceed 64 KB (`content` / `thinking` fields). Always use `bufio.Reader.ReadBytes('\n')` — never `bufio.Scanner`.
3. **Partial-line safety during live tailing:** When `ReadBytes('\n')` returns `io.EOF` without a trailing `\n`, do **not** advance `offset` past that incomplete line; wait for the next flush.
4. **Memory discipline:** Drop full `content` and `thinking` text during startup/tailing. Retain only step metadata, token counts, tool names, truncated error messages (<= 200 chars), and short `<= 110`-char previews for `USER_INPUT`, `SYSTEM_MESSAGE`, and `CHECKPOINT`. Full step payloads (`transcript_full.jsonl`) are read lazily on demand via `Store.GetStepDetail` (always validating `convID` against `s.convs`).
5. **Tab-Close Auto-Exit & SSE Resilience:** `Server` tracks browser tabs by `clientId` (`GET /api/events?clientId=...`) separately from passive SSE drops. Passive SSE disconnects on identified tabs never remove the tab or trigger auto-exit; only `POST /api/client/close?clientId=...` (fired on `pagehide`, never `visibilitychange`) removes a tab and schedules `--exit-grace` shutdown when no tabs or anonymous connections remain. `handleEvents` sends `retry: 1500` and 25s `event: ping` heartbeats; `app.js` recovers from `EventSource.CLOSED`, stale sockets, `visibilitychange`, `resume`, `online`, and `pageshow`.
6. **Frontend Web Standards:**
   - Keep zero external runtime JS/CSS dependencies so the binary works completely offline.
   - Maintain `color-scheme: light dark` on `:root` with `@media (prefers-color-scheme: dark)` + `@supports (color: light-dark(...))` fallbacks. Never animate `scrollbar-color`.
   - Sortable tables use `<button type="button" commandfor="..." command="--sort">` inside `<th scope="col">`, feature-detect `commandForElement` before attaching a fallback `click` handler, and move existing `<tr>` nodes in-place (`moveBefore` / `appendChild`) without rebuilding `<tbody>`.
   - Modal `<dialog>` uses `showModal()` and `closedby="any"` with a `!('closedBy' in HTMLDialogElement.prototype)` backdrop click fallback.
   - CSS-driven 24×24 SVG icon engine in `styles.css`: inline SVG mask tokens (`--icon-*`), `@property --icon-start`/`--icon-end` (`inherits: false`), `@container style(...)`, `.icon-start`/`.icon:empty` `image-set()` fallbacks, and Safari `@layer` workarounds. Every `.ic-*` class must set both `--icon` and `--icon-start`. Icon-only interactive controls must carry both `title` and `aria-label`; non-interactive icon-only badges must carry `role="img"`, `title`, and `aria-label`; never inject `textContent` into `.icon:empty` buttons.

## Build & Verification Commands

```bash
# Check frontend JS syntax
node --check internal/web/static/app.js

# Run tests (with race detector)
go test -race -v ./...

# Build current platform
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o agy-stats ./cmd/agy-stats

# Cross-compile Linux, Windows, macOS
make build-all
# or
./scripts/build.sh
```
