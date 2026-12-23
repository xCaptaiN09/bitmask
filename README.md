# bitmask

Token-optimized coding agent CLI in pure Go (`CGO_ENABLED=0`) enforcing prompt-cache economics, byte-deterministic serialization, and an append-only event log.

Canonical spec: [docs/master_cli_spec.md](docs/master_cli_spec.md). Hard invariants: [AGENTS.md](AGENTS.md).

## Build & Test

```sh
CGO_ENABLED=0 go build ./cmd/bitmask
CGO_ENABLED=0 go test -v ./... && CGO_ENABLED=0 go vet ./...
```

## Subcommands & Flags

```sh
bitmask                       # interactive TUI (runs first-run setup if unconfigured)
bitmask setup                 # configure provider, endpoint, key, model, mode, effort
bitmask --continue            # resume latest session in current repo
bitmask --resume <id>         # resume specific session by ID
bitmask sessions [--all]      # list saved sessions (current repo by default)
bitmask run [--yes] <prompt>  # headless single-shot client over JSON-RPC pipe
bitmask serve                 # headless NDJSON JSON-RPC 2.0 engine on stdio
bitmask eval [flags]          # golden-task record/replay harness
```

Common flags:
- `--provider anthropic|openai`
- `--base-url <url>`
- `--model <id>`
- `--mode frontier|guided` (thread-locked: `frontier` = `bash` + `invoke`; `guided` = `bash`, `read`, `edit`, `write` + `invoke`)
- `--effort low|medium|high|max` (default `medium`, session-scoped)
- `--sessions-dir <dir>` (default `$XDG_DATA_HOME/bitmask/sessions/` or `~/.local/share/bitmask/sessions/`)
- `--workdir <dir>`
- `--yes` (auto-approve `bash` commands for headless/eval)
- `--rolling-cache` (use rolling last-block Anthropic `cache_control` fallback)

Eval flags:
- `--tasks testdata/eval`
- `--mode replay|live` (default `replay`, offline, zero network)
- `--record` (overwrite `cassette.ndjson` in `live` mode)
- `--json`
- `--max-cost <usd>` / `--min-cache-hit <0..1>` / `--max-wasted-ratio <0..1>`

## Environment Variables

- `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` / `BITMASK_API_KEY`
- `BITMASK_PROVIDER`, `BITMASK_BASE_URL`, `BITMASK_MODEL`, `BITMASK_MODE`, `BITMASK_EFFORT`
- `BITMASK_SESSIONS_DIR`, `BITMASK_ROLLING_CACHE`

## TUI Slash Commands

- `/effort <low|medium|high|max>` — session-scoped; confirms before non-cache-safe mid-thread changes
- `/model <id>` — fresh log pre-turn-1; recommends `/handoff` or confirms cold re-bill mid-thread
- `/mode <frontier|guided>` — pre-turn-1 only
- `/handoff [model]` — deterministic state packet + linked child session (`handoff.marker` on old log)
- `/new` — start a fresh session log
- `/resume [id]` — interactive picker or direct load (verifies hash chain and re-seeds read residency)
- `/cost` — token, cache-hit %, reconciliation ratio, and USD totals
- `/approvals [list|clear]` — inspect or clear cached `bash` approvals
- `/clear` — clears viewport only (never mutates session log)
- `/quit` — exit cleanly (`Ctrl+C` cancels active turn, or exits when idle)

Approval prompt keys: `y` approve once, `a` approve & cache, `n` deny.
Input keys: `enter` submits, `shift+enter` / `alt+enter` inserts newline.

## Running Eval

```sh
./bitmask eval
./bitmask eval --json --min-cache-hit 0.5 --max-wasted-ratio 0.5
```
