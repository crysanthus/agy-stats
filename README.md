<p align="center">
  <img src="docs/logo.svg" alt="agy-stats logo" width="84" height="84">
</p>

# agy-stats

A lightweight, single-binary Go telemetry dashboard for **Google Antigravity** (`~/.gemini/antigravity`) with real-time Server-Sent Events (SSE) updates, rolling quota window summaries, and step-by-step action/context inspection.

![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)
![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)
![Zero Dependencies UI](https://img.shields.io/badge/Web%20UI-Embedded%20%2F%20Zero%20JS%20Deps-blue)

---

## Screenshots

### Overview Dashboard — Rolling Quota Windows, Est. Cost & Cache Savings, Time Series & Breakdowns
![agy-stats Overview Dashboard](docs/screenshots/overview.png)

### Conversation Dig-Deep — Subagent Rollups, Context Window Growth, Tools & Step Timeline
![agy-stats Conversation Dig-Deep Modal](docs/screenshots/conversation-detail.png)

### Actions & Tools Impact — Tool-Category Icons, Context Bloat & Est. Bloat Cost
![agy-stats Actions and Tools](docs/screenshots/tools.png)

---

## Why `agy-stats`?

Google Antigravity stores per-step token telemetry locally in `transcript.jsonl` files and conversation metadata in SQLite (`conversation_summaries.db`), while its desktop UI only shows high-level quota pools. `agy-stats` turns those local logs into a fast, read-only observability dashboard (~11 MB binary, ~19 MB RAM) with live updates as your agents work.

### Key Features

- **Live Telemetry & Tab-Close Auto-Exit (SSE + `fsnotify`):** Incrementally tails `brain/*/.system_generated/logs/transcript.jsonl` by byte offset and monitors SQLite WAL updates without locking Antigravity. Resilient SSE (`event: ping` heartbeats + automatic reconnect on tab wake, visibility, online, and bfcache restore) keeps the server alive across idle background tab freezing and OS sleep, while `--auto-exit` shuts down only after the last open browser tab actually closes (`POST /api/client/close`).
- **Rolling Quota Windows:** Tracks **Last 5 Hours**, **Last 24 Hours**, **Last 7 Days**, and **All Time** totals across **Fresh Input**, **Cache Read**, **Output**, and **Cache Hit %**, plus live 5-minute burn rate (`tok/m` and `~/hr`).
- **Estimated API Cost & Cache Savings:** Computes per-1M-token USD estimates across rolling windows, a **Tokens / Est. Cost ($)** time-series chart toggle, conversations, and tool context-bloat cost, with an in-app **Pricing Rates** modal and customizable `--pricing-file` overrides.
- **Surface, Model & Project Breakdowns:** Separates Antigravity App vs. Antigravity CLI (`agy`), model variants, and workspaces/projects with interactive cross-filtering.
- **Dig-Deep Conversation Inspector:** Click any conversation to inspect direct vs. rolled-up subagent totals, a **Context Window Growth** SVG chart (marking `CHECKPOINT` compactions and `ERROR_MESSAGE` events), child subagents, and a filterable step-by-step timeline.
- **On-Demand Step Inspector:** Filter steps by `User Prompts`, `System Messages`, `Model Steps`, or `Compactions & Errors`, and click any step to lazily inspect full `USER_INPUT` prompts, runtime `SYSTEM_MESSAGE` payloads, `CHECKPOINT` summaries, model `thinking`, `tool_calls` arguments, and `GENERIC` tool outputs from `transcript_full.jsonl` with zero baseline RAM overhead.
- **Actions & Tool Context Bloat:** Ranks tools (`run_command`, `read_file`, `edit_file`, `exit_plan_mode`, `webview_browser`, etc.) by call count, **Context Bloat** (fresh `input_tokens` added on the immediately following model step), and estimated bloat cost.
- **Zero-Runtime-Dependency Web UI:** Embedded via `go:embed`, featuring a CSS-driven 24×24 SVG icon system with compact icon-only controls/badges and hover tooltips, adaptive light/dark theme (`prefers-color-scheme` + `light-dark()`), accessible sortable tables, and native `<dialog>` modals.

---

## Quick Start

### Run directly from source

```bash
git clone https://github.com/crysanthus/agy-stats.git
cd agy-stats
go run ./cmd/agy-stats
# Automatically opens http://127.0.0.1:7331 in your default browser and exits when you close the tab
```

### Terminal-only summary (`--once`)

```bash
go run ./cmd/agy-stats --once
```

### CLI Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--addr` | `127.0.0.1:7331` | HTTP listen address |
| `--data-dir` | `~/.gemini/antigravity` | Path to the local Antigravity data directory |
| `--once` | `false` | Print a one-shot summary table to stdout and exit |
| `--pricing-file` | `""` | Optional JSON file overriding per-1M-token model pricing (USD) |
| `--open` | `true` | Open the dashboard in your default browser on startup (`--open=false` to skip) |
| `--auto-exit` | `true` | Automatically shut down after the last browser tab closes (`--auto-exit=false` to keep running) |
| `--exit-grace` | `5s` | Grace period after the last browser tab closes before shutting down (allows page reloads) |

---

## Build Commands (Linux, Windows, macOS)

`agy-stats` uses pure-Go SQLite (`modernc.org/sqlite`), so cross-compiling with `CGO_ENABLED=0` works from any host OS with no C toolchain required.

### Linux

```bash
# x86_64 (amd64)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/agy-stats-linux-amd64 ./cmd/agy-stats

# ARM64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/agy-stats-linux-arm64 ./cmd/agy-stats
```

### Windows

```bash
# x86_64 (amd64)
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/agy-stats-windows-amd64.exe ./cmd/agy-stats

# ARM64
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/agy-stats-windows-arm64.exe ./cmd/agy-stats
```

*(In PowerShell, set `$env:CGO_ENABLED="0"; $env:GOOS="windows"; $env:GOARCH="amd64"` before `go build -trimpath -ldflags="-s -w" -o dist\agy-stats-windows-amd64.exe .\cmd\agy-stats`.)*

### macOS

```bash
# Apple Silicon (M1/M2/M3/M4 - arm64)
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/agy-stats-darwin-arm64 ./cmd/agy-stats

# Intel (amd64)
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/agy-stats-darwin-amd64 ./cmd/agy-stats
```

### Build All Platforms at Once

```bash
make build-all
# or
./scripts/build.sh
```

---

## Architecture

```text
~/.gemini/antigravity/
  ├── brain/<conv-id>/.system_generated/logs/transcript.jsonl  ──► Incremental tailer (fsnotify + byte offset)
  └── conversation_summaries.db (mode=ro)                      ──► Metadata & active status reader (modernc.org/sqlite)
                                                                      │
                                                                      ▼
                                                         In-memory Store (Go)
                                                                      │
                                          ┌───────────────────────────┴───────────────────────────┐
                                          ▼                                                       ▼
                           HTTP + SSE Server (:7331)                                      CLI `--once` summary
                     (go:embed vanilla HTML/CSS/SVG/JS)
```

### How Metrics Are Calculated

| Metric | Formula / Source |
| --- | --- |
| **Fresh Input** | `input_tokens` on `PLANNER_RESPONSE` / `CHECKPOINT` steps (uncached prompt tokens) |
| **Cache Read** | `cache_read_tokens` (prompt prefix served from cache) |
| **Output** | `output_tokens` (generated + reasoning tokens) |
| **Context Size** | `input_tokens + cache_read_tokens` at that step |
| **Cache Hit %** | `cache_read_tokens / (input_tokens + cache_read_tokens)` |
| **Context Bloat** | Fresh `input_tokens` of the immediately following `PLANNER_RESPONSE` (before any `USER_INPUT` or `CHECKPOINT`), split evenly when multiple tools run in one step |
| **Est. Cost & Cache Saved** | Estimated API-equivalent USD using published per-1M-token rates (`Fresh Input + Cache Read + Output`), plus savings vs. uncached input (`cache_read_tokens × (inputRate - cacheRate) / 1e6`) |
| **Subagent Rollup** | Groups child conversations (`nesting_depth > 0`) via `parent_conversation_id` into their parent thread |

> **Note:** Official quota percentages are enforced server-side by Google Antigravity and are not stored locally in plaintext. Estimated USD costs reflect API-equivalent consumption pricing rather than flat-rate subscription billing (Pro/Ultra/Free); legacy pre-Nov 21, 2026 steps without a logged model name are marked unpriced.

#### Built-in Default Pricing (USD per 1M Tokens)

| Model Family | Fresh Input | Cache Read | Output (incl. thinking) |
| --- | ---: | ---: | ---: |
| `gemini-4-neon` | `$3.00` | `$0.15` | `$15.00` |
| `gemini-4-carbon` | `$4.00` | `$0.20` | `$20.00` |
| `gemini-4-hydrogen` | `$1.50` | `$0.075` | `$7.50` |
| `gemini-3.8-flash` / `3.7-flash` | `$0.75` | `$0.075` | `$3.75` |
| `claude-opus-5-5` | `$4.00` | `$0.20` | `$20.00` |
| `claude-sonnet-5-5` | `$2.00` | `$0.10` | `$10.00` |

Override or add model families via `--pricing-file rates.json`:

```json
{
  "rates": {
    "gemini-3.8-flash": {
      "inputPerMillion": 1.50,
      "cacheReadPerMillion": 0.15,
      "outputPerMillion": 7.50
    }
  }
}
```

---

## HTTP API

| Endpoint | Description |
| --- | --- |
| `GET /` | Embedded web dashboard |
| `GET /api/summary?range=5h\|24h\|7d\|30d\|all&surface=&model=&project=` | Rolling windows, breakdowns, time series, top tools, and live snapshot |
| `GET /api/conversations?range=...&rollup=true\|false&q=...` | Filtered conversation summaries |
| `GET /api/conversations/{id}` | Deep-dive step timeline, context growth, child subagents, and per-conversation tools |
| `GET /api/conversations/{id}/steps/{stepIndex}?full=false\|true` | Lazily read full `USER_INPUT`, `SYSTEM_MESSAGE`, `thinking`, `tool_calls` args, and `GENERIC` outputs from `transcript_full.jsonl` |
| `GET /api/tools?range=...` | Ranked tool call counts and context bloat impact |
| `GET /api/pricing` | Active per-1M-token USD pricing catalog, source, and disclaimer |
| `GET /api/events?clientId=...` | Server-Sent Events stream (`event: update` on store changes and 25s `event: ping` heartbeats) |
| `POST /api/client/close?clientId=...` | Signals an explicit browser tab close so `--auto-exit` ignores passive idle/sleep drops |

---

## Development

```bash
go test -v ./...
```

---

## License

[MIT](LICENSE)
