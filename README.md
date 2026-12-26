# ◧ bitmask

**The cache-first coding agent.** Pure Go, one static binary, your keys and your machine.

bitmask competes on the metrics that actually matter: **cost-to-green**, **turns-to-green**, and **wasted-token ratio** — measured by a built-in record/replay eval harness, not vibes. Every session is an append-only, hash-chained event log; every API request is a byte-exact pure projection of that log, so prompt caches stay warm and replays stay deterministic.

```sh
curl -fsSL https://raw.githubusercontent.com/xCaptaiN09/bitmask/main/install.sh | sh
bitmask
```

First run opens a friendly setup wizard: pick a provider, paste a key or sign in with your subscription, choose a model, done.

## Why bitmask

| | bitmask | typical agent CLIs |
|---|---|---|
| Prompt prefix | byte-exact, hash-pinned, CI-enforced | best-effort |
| Session log | append-only NDJSON, hash-chained, resumable | opaque |
| Compaction | deterministic handoff (zero LLM cost) | lossy LLM summaries |
| Tool output | context-scaled spill to temp dir + read dedup | full dump into context |
| Undo | git shadow-ref checkpoints, `/undo` per turn | manual |
| Shell safety | cached command-hash approval gate + Linux Landlock sandbox | y/n prompts |
| Secrets | regex redaction before anything hits disk | logged verbatim |
| Subagents | `invoke` scout (read-only, cheap model) / task | none or heavy |
| Eval | 5 golden tasks, offline replay, cost/cache/waste gates | none |
| Binary | ~14 MB static, `CGO_ENABLED=0`, no runtime deps | node/python runtimes |

## Providers

**Subscriptions (browser OAuth):**
- **ChatGPT / Codex** — `bitmask login codex` (Plus/Pro plan, Responses API)
- **Google Antigravity** — `bitmask login antigravity` (Gemini & Claude via your plan)

**API keys:** Anthropic, OpenAI, Google Gemini (native, with thinking), DeepSeek, OpenRouter, Groq, Mistral, xAI, Together, Cerebras, Z.ai GLM, Moonshot Kimi, and any OpenAI/Anthropic-compatible relay.

**Local:** Ollama, LM Studio — no key needed.

```sh
bitmask --provider gemini --model gemini-2.5-flash
bitmask --provider codex
bitmask --provider openai --base-url https://api.deepseek.com/v1 --model deepseek-chat
```

## Everyday use

```sh
bitmask                        # interactive TUI
bitmask -p "fix the failing test in ./api"   # headless one-shot
git diff | bitmask -p "review this diff"     # stdin prompt
bitmask --continue             # resume latest session in this repo
bitmask --resume <id>          # resume a specific session
bitmask sessions               # list saved sessions
bitmask update                 # self-update from GitHub releases
```

Inside the TUI — everything is arrow-key driven. Type `/` for the command
palette, or run a command bare to open its picker: ↑/↓ move, ←/→ page,
enter selects, esc backs out. No typing required for options.

- `/model` — live model list from your actual plan (Codex catalog incl. legacy
  slugs, Antigravity quota catalog, Gemini/OpenAI/Anthropic `/models`); locked
  models shown, not hidden; new plan models appear without a bitmask update
- `/effort` — live reasoning levels for the active model (catalog `supported_reasoning_levels`)
- `/provider` — switch between configured API keys and subscription logins
- Settings are remembered: your last provider, model, effort, mode, permissions,
  sandbox and thinking choice carry into the next launch (per-provider model
  memory, stored in `~/.local/state/bitmask/last.json`); `/setup` sets the baseline
- `/login` — sign in to ChatGPT/Codex or Antigravity without leaving the TUI
- `/permissions` — `approval` (ask first) · `auto` (safe commands silent, risky ask) · `full` (no prompts)
- `/thinking` — show or hide streamed reasoning text
- `/resume` — pick a saved session; `/new`, `/fork`, `/handoff` (`/compact`) manage threads
- `/status` — account, plan, usage, context, cache, permissions, sandbox
- `/trace` — steps, tool events, payload sizes, timings · `/ps [id|last]` — shell history + full output · `/diff [id]` — full file diffs
- `/undo` — revert the last turn's file changes (git shadow checkpoints, your branches untouched)
- `/sandbox` — `off` · `workspace-write` · `read-only` (Linux Landlock)
- `/cost` — spend, cache-hit ratio, break-even ledger · `/approvals` — cached bash approvals
- `/attach <path>` — stage a file/image/pdf for the next prompt · `@path` inline · `!command` direct shell
- `/detach` — drop staged attachments · `/copy` — copy last reply to clipboard
- `/init`, `/export`, `/mcp`, `/setup`, `/clear`, `/help`, `/exit` (prints resume id)

Input superpowers:

- Drag & drop files into the terminal (or paste their paths) → staged as
  `[image1]`, `[pdf1]`, `[file1]` tokens; images, PDFs and `.docx` attach natively
  (PDFs go to the model as documents, `.docx` is extracted to text)
- Large pastes collapse to `[pasted N lines]` — the full text travels with the
  prompt on submit, the input stays readable
- Backspace a token away to unstage it — deleted `[image1]`/`[pdf1]`/`[pasted …]`
  tokens are never sent; `/detach` drops everything staged
- `ctrl+v` pastes a clipboard image (Wayland `wl-paste`, X11 `xclip` fallback)
- `ctrl+shift+v` pastes text · `ctrl+shift+c` copies the last reply (OSC52)

The model can delegate via `invoke`: **scout** (read-only exploration on a cheap model) and **task** (autonomous subtask with its own session and rolled-up cost).

## Headless & scripting

```sh
bitmask -p "add unit tests for parser.go" --output-format json        # one JSON result
bitmask -p "..." --output-format stream-json                          # NDJSON event stream
bitmask serve                                                         # JSON-RPC 2.0 engine on stdio
```

Exit code is non-zero on turn failure. `--yes` auto-approves bash for CI/eval.

## MCP servers

`~/.config/bitmask/mcp.json`:

```json
{ "servers": { "filesystem": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "/path"] } } }
```

Tools appear as `mcp__<server>__<tool>`, frozen into the session at start. `/mcp` lists them.

## Configuration

`~/.config/bitmask/config.json` (0600). Env overrides: `BITMASK_PROVIDER`, `BITMASK_MODEL`, `BITMASK_API_KEY`, `BITMASK_BASE_URL`, `BITMASK_MODE`, `BITMASK_EFFORT`, `BITMASK_SANDBOX`, `BITMASK_CHECKPOINTS`, `BITMASK_REDACT`, plus per-provider key vars (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, ...).

Notable options: `checkpoints` (default true), `sandbox` (`off`/`workspace-write`/`read-only`), `redact` (default true), `verify_command` (completion gate — runs before the agent may report done), `diagnostics` (`auto` syntax checks after edits), `keepalive` (cache warming), `accent` (TUI color).

## Eval harness

```sh
bitmask eval                          # offline replay of 5 golden tasks
bitmask eval --mode live --record     # record cassettes against a real provider
bitmask eval --max-cost 0.05 --min-cache-hit 0.5 --max-wasted-ratio 0.15
```

Reports cost-to-green, turns-to-green, cache-hit %, wasted-token ratio, and enforces byte-exact prefix invariants on every task log.

## Crash logs

A panic anywhere in the turn pipeline (provider adapters, tools, rendering) is
recovered: the turn aborts with an error, the TUI stays alive, and the terminal
is restored. Every crash writes a timestamped report — reason, session context,
and the full goroutine stack — to:

```
$XDG_STATE_HOME/bitmask/crashes/   (default ~/.local/state/bitmask/crashes/)
```

The path is printed in the transcript (`crash log saved: …`) and on exit, so a
failure is never silent. Attach that file when reporting a bug.

## Build from source

```sh
CGO_ENABLED=0 go build -o bitmask ./cmd/bitmask
CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go vet ./...
```

Go 1.24+. Only dependencies: Charm v2 TUI libraries. Linux Landlock sandbox degrades gracefully to the approval gate on other platforms.

## Architecture

Canonical spec: [docs/master_cli_spec.md](docs/master_cli_spec.md). Hard invariants: [AGENTS.md](AGENTS.md).

- `internal/session` — hash-chained NDJSON event log, pure `Render(log)` projection, prefix CI
- `internal/provider` — Anthropic / OpenAI-compat / native Gemini / Codex Responses / Antigravity adapters, capability tables, SSE
- `internal/tools` — frozen toolsets per mode, spill, residency dedup, approval gate, Landlock
- `internal/engine` — turn loop, handoff, checkpoints, breaker, gate, subagents, MCP
- `internal/tui` — Bubble Tea v2, protocol-only boundary
- `internal/eval` — record/replay golden tasks

## Credits

bitmask stands on open source. OAuth flow constants and API contracts were studied from [openai/codex](https://github.com/openai/codex) (Apache-2.0) and [NoeFabris/opencode-antigravity-auth](https://github.com/NoeFabris/opencode-antigravity-auth) (MIT); TUI built with [Charm v2](https://charm.land) (MIT). See [CREDITS.md](CREDITS.md).

## License

MIT