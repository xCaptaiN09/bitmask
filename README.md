<div align="center">

# ◧ bitmask

**The cache-first coding agent for your terminal.**
Pure Go · one static binary · your keys, your subscriptions, your machine.

[![Release](https://img.shields.io/github/v/release/xCaptaiN09/bitmask?color=2ea88a&label=release)](https://github.com/xCaptaiN09/bitmask/releases/latest)
[![CI](https://github.com/xCaptaiN09/bitmask/actions/workflows/ci.yml/badge.svg)](https://github.com/xCaptaiN09/bitmask/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/xCaptaiN09/bitmask?color=2ea88a)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platforms](https://img.shields.io/badge/platform-linux%20%7C%20macos%20%7C%20windows-555)](https://github.com/xCaptaiN09/bitmask/releases/latest)

</div>

---

## Install

One command. No runtime, no root, no package manager:

```sh
curl -fsSL https://raw.githubusercontent.com/xCaptaiN09/bitmask/main/install.sh | sh
bitmask
```

The installer detects your OS/arch, downloads the latest release, **verifies its
SHA-256 checksum**, and drops a single ~14 MB static binary into `~/.local/bin`.
First run opens a friendly setup wizard: pick a provider, paste a key or sign in
with your subscription, choose a model — done.

<details>
<summary>Other ways to install</summary>

```sh
# pin a version / custom dir
BITMASK_VERSION=v0.2.0 BITMASK_INSTALL_DIR=~/bin sh -c "$(curl -fsSL https://raw.githubusercontent.com/xCaptaiN09/bitmask/main/install.sh)"

# Go users
go install github.com/xCaptaiN09/bitmask/cmd/bitmask@latest

# from source
git clone https://github.com/xCaptaiN09/bitmask && cd bitmask
CGO_ENABLED=0 go build -o bitmask ./cmd/bitmask

# self-update later, from inside bitmask
bitmask update
```

Windows: grab the `.zip` from [Releases](https://github.com/xCaptaiN09/bitmask/releases/latest)
(experimental — the bash tool needs `sh` in PATH, e.g. Git Bash). Linux and macOS
are the primary targets; the Landlock sandbox is Linux-only and degrades to the
approval gate elsewhere.

</details>

## Screenshots

| | |
|:---:|:---:|
| ![Welcome](docs/screenshots/welcome.png) | ![Chat](docs/screenshots/chat.png) |
| *Welcome — live cache, context and cost telemetry* | *Chat on your ChatGPT plan — live model & effort* |
| ![Providers](docs/screenshots/providers.png) | ![Palette](docs/screenshots/palette.png) |
| *`/provider` — keys and subscriptions, one picker* | *Type `/` — every command, arrow-key driven* |

## Why bitmask

bitmask competes on the metrics that actually matter — **cost-to-green**,
**turns-to-green**, **wasted-token ratio** — and measures them with a built-in
eval harness instead of claiming them. Every session is an append-only,
hash-chained event log; every API request is a byte-exact projection of that
log, so prompt caches stay warm and replays stay deterministic.

| | bitmask | typical agent CLIs |
|---|---|---|
| Prompt prefix | byte-exact, hash-pinned, **CI-enforced** | best-effort |
| Session log | append-only NDJSON, hash-chained, resumable | opaque |
| Compaction | deterministic handoff — zero LLM cost, zero loss | lossy LLM summaries |
| Tool output | context-scaled spill to temp dir + read dedup | full dump into context |
| Undo | git shadow-ref checkpoints, `/undo` per turn | manual |
| Shell safety | approval gate + **Linux Landlock kernel sandbox** | y/n prompts |
| Secrets | regex redaction before anything hits disk | logged verbatim |
| Models & effort | **live from your actual plan** — quota, locks, new models | hardcoded lists |
| Subagents | `invoke` scout (read-only, cheap model) / task | none or heavy |
| Eval | golden tasks, offline replay, cost/cache/waste gates | none |
| Binary | ~14 MB static, `CGO_ENABLED=0`, no runtime deps | node/python runtimes |

## Providers

One CLI for everything you pay for.

**Subscriptions — browser sign-in, no API key:**

```sh
bitmask login codex         # ChatGPT Plus/Pro (Codex)
bitmask login antigravity   # Google Antigravity (Gemini & Claude via your plan)
```

**API keys:** Anthropic · OpenAI · Google Gemini (native, with thinking) ·
DeepSeek · OpenRouter · Groq · Mistral · xAI · Together · Cerebras · Z.ai GLM ·
Moonshot Kimi · any OpenAI/Anthropic-compatible relay.

**Local:** Ollama · LM Studio — no key needed.

```sh
bitmask --provider codex
bitmask --provider gemini --model gemini-2.5-flash
bitmask --provider openai --base-url https://api.deepseek.com/v1 --model deepseek-chat
```

`/model` and `/effort` fetch the **live catalog from your plan**: locked models
are shown with the reason, quotas and reset times are visible, and new models
appear without a bitmask update. Your last provider, model, effort, mode,
permissions, sandbox and thinking choice are remembered across launches
(per-provider memory in `~/.local/state/bitmask/last.json`).

## Everyday use

```sh
bitmask                                    # interactive TUI
bitmask -p "fix the failing test in ./api" # headless one-shot
git diff | bitmask -p "review this diff"   # stdin prompt
bitmask --continue                         # resume latest session in this repo
bitmask --resume <id>                      # resume a specific session
bitmask sessions                           # list saved sessions
bitmask update                             # self-update from GitHub releases
```

Everything in the TUI is arrow-key driven: type `/` for the command palette, or
run a command bare to open its picker — ↑/↓ move, ←/→ page, enter selects, esc
backs out. No typing required for options.

### Commands

| | |
|---|---|
| `/model` `/effort` | live model & reasoning-effort pickers from your plan |
| `/provider` `/login` | switch keys/subscriptions · sign in without leaving the TUI |
| `/permissions` | `approval` (ask first) · `auto` (safe silent, risky ask) · `full` |
| `/thinking` `/sandbox` `/mode` | show/hide reasoning · Landlock sandbox · frontier/guided toolset |
| `/status` `/cost` `/trace` | account & plan · spend & cache ledger · steps, tokens, timings |
| `/ps` `/diff` | shell history + full output · full colored file diffs |
| `/undo` `/checkpoints` | revert last turn's file changes · list git shadow snapshots |
| `/resume` `/new` `/fork` `/handoff` | session picker · fresh · branch · deterministic compaction (`/compact`) |
| `/attach` `/detach` `@file` `!cmd` | stage files/images/PDFs · drop staged · inline attach · direct shell |
| `/copy` `/export` `/init` `/mcp` | copy reply · markdown transcript · create AGENTS.md · MCP tools |
| `/approvals` `/setup` `/clear` `/help` `/exit` | cached bash approvals · wizard · viewport · help · quit (prints resume id) |

### Input superpowers

- **Drag & drop** files into the terminal (or paste their paths) → staged as
  `[image1]` `[pdf1]` `[file1]` tokens. Images and PDFs attach natively on all
  four wire formats; `.docx` is extracted to text.
- **Large pastes collapse** to `[pasted N lines]` — the full text travels with
  the prompt on submit, the input stays readable.
- **Backspace a token to unstage it** — deleted tokens are never sent.
- `ctrl+v` pastes a clipboard **image** (Wayland `wl-paste`, X11 `xclip` fallback)
  · `ctrl+shift+v` pastes text · `ctrl+shift+c` copies the last reply (OSC52).
- `AGENTS.md` / `CLAUDE.md` are loaded automatically and frozen into the session.

### While the agent works

- **Progress breaker** — steers after 3 identical failures, aborts at 5.
- **Delta diagnostics** — syntax checks after every edit, fed back inline.
- **Completion gate** — `verify_command` must pass before the agent may report done.
- **Subagents** — `invoke` scout (read-only exploration on a cheap model) and
  task (autonomous subtask, own session, rolled-up cost).
- **Checkpoints** — a git shadow snapshot per turn; `/undo` reverts without ever
  touching your branch or index.
- **Crash containment** — a panic aborts the turn, not the terminal; a full
  report lands in `~/.local/state/bitmask/crashes/` and the path is printed.

## Headless & scripting

```sh
bitmask -p "add unit tests for parser.go" --output-format json        # one JSON result
bitmask -p "..." --output-format stream-json                          # NDJSON event stream
bitmask serve                                                         # JSON-RPC 2.0 engine on stdio
```

Exit code is non-zero on turn failure. `--yes` auto-approves bash for CI.

## MCP servers

`~/.config/bitmask/mcp.json`:

```json
{ "servers": { "filesystem": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "/path"] } } }
```

Tools appear as `mcp__<server>__<tool>`, frozen into the session at start.
`/mcp` lists them.

## Configuration

`~/.config/bitmask/config.json` (0600). Env overrides: `BITMASK_PROVIDER`,
`BITMASK_MODEL`, `BITMASK_API_KEY`, `BITMASK_BASE_URL`, `BITMASK_MODE`,
`BITMASK_EFFORT`, `BITMASK_SANDBOX`, `BITMASK_CHECKPOINTS`, `BITMASK_REDACT`,
plus per-provider key vars (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`,
`GEMINI_API_KEY`, …).

Notable options: `checkpoints` (default true) · `sandbox`
(`off`/`workspace-write`/`read-only`) · `redact` (default true) ·
`verify_command` (completion gate) · `diagnostics` (post-edit syntax checks) ·
`keepalive` (cache warming) · `accent` (TUI color).

## Eval harness

Efficiency is measured, not vibes:

```sh
bitmask eval                          # offline replay of 5 golden tasks — free
bitmask eval --mode live --record     # record cassettes against a real provider
bitmask eval --max-cost 0.05 --min-cache-hit 0.5 --max-wasted-ratio 0.15
```

Reports cost-to-green, turns-to-green, cache-hit %, wasted-token ratio, and
enforces the byte-exact prefix invariant on every task log. Budget gates fail
the run — CI runs this on every commit.

## Architecture

Canonical spec: [docs/master_cli_spec.md](docs/master_cli_spec.md) · hard
invariants: [AGENTS.md](AGENTS.md).

| Package | Role |
|---|---|
| `internal/session` | hash-chained NDJSON event log, pure `Render(log)` projection, prefix CI |
| `internal/provider` | Anthropic / OpenAI-compat / native Gemini / Codex Responses / Antigravity adapters, capability tables, SSE |
| `internal/tools` | frozen toolsets per mode, spill, residency dedup, approval gate |
| `internal/sandbox` | Linux Landlock kernel sandbox |
| `internal/engine` | turn loop, handoff, checkpoints, breaker, gate, subagents, MCP |
| `internal/tui` | Bubble Tea v2, protocol-only boundary |
| `internal/eval` | record/replay golden tasks with budget gates |

```sh
CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go vet ./...   # full suite + prefix CI
```

## Credits

bitmask stands on open source. OAuth flow constants and API contracts were
studied from [openai/codex](https://github.com/openai/codex) (Apache-2.0) and
[NoeFabris/opencode-antigravity-auth](https://github.com/NoeFabris/opencode-antigravity-auth)
(MIT); TUI built with [Charm v2](https://charm.land) (MIT). See [CREDITS.md](CREDITS.md).

## License

[MIT](LICENSE)