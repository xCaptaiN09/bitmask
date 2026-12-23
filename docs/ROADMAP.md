# Roadmap addendum — approved expansion (2026-12-23)

The v1 MVP (Milestones 1–6 in `master_cli_spec.md`) shipped. Cap approved the
following expansion to a production-complete CLI. All items below are built,
tested, and committed; hard invariants in `AGENTS.md` still apply.

## M7 — Agent context & product UX
- AGENTS.md / BITMASK.md / CLAUDE.md loading (global + repo + nested cwd), frozen into the session header at start.
- `@file` / `@"path with spaces"` mentions; image attachments (png/jpeg/gif/webp) rendered per provider.
- `!command` shell passthrough (user-typed = approved), logged as user context.
- `/init` (deterministic AGENTS.md template), `/export` (markdown transcript).
- Headless `-p`, stdin prompts, `--output-format text|json|stream-json`, `version`.

## M8 — Safety & undo
- Git shadow-ref checkpoints (`refs/bitmask/<session>/<n>`), captured pre-turn; `/undo`, `/checkpoints`. HEAD/index/branches never touched.
- Linux Landlock bash sandbox (`off` / `workspace-write` / `read-only`) via re-exec helper; graceful fallback to the confirmation gate.
- Secret redaction pre-append hook (tool results + message text; thinking blocks untouched).

## M9 — Providers & subscriptions
- Native Gemini adapter (thinking budgets, thought signatures, implicit cache accounting).
- ChatGPT/Codex subscription OAuth (PKCE, localhost:1455) + Responses API adapter (encrypted reasoning replay, prompt_cache_key).
- Antigravity subscription OAuth (Google PKCE, localhost:51121) + Code Assist gateway adapter (project discovery, envelope).
- `bitmask login|logout|auth`; auto-refresh BearerAuth; 17 setup presets incl. Groq, Mistral, xAI, Together, Cerebras, Z.ai, Moonshot, LM Studio.

## M10 — Efficiency engine
- Progress breaker (3 identical failures → steer, 5 → abort).
- Delta diagnostics (gofmt/ast/node --check/sh -n/json after edit/write).
- Completion gate (`verify_command`, max 2 retries).
- Cache keepalive (opt-in, Anthropic, 1-token pings near TTL) + break-even ledger in `/cost`.

## M11 — Delegation & interoperability
- `invoke` skills: `scout` (read-only Landlock, cheap model) and `task` (full guided, parent approval gate); child sessions linked, cost rolled into parent ledger.
- MCP stdio client (`mcp.json`), tools frozen per session as `mcp__server__tool`.
- `/fork` — byte-identical rendered prefix in a new linked session.

## M12 — Product polish
- Clean typographic wordmark (◧ bitmask), configurable accent, no ASCII art.
- Setup wizard: grouped providers, subscription OAuth flows, accent picker.
- `install.sh` (checksum-verified), GitHub Actions release matrix, `bitmask update`.
- README, CREDITS.md, this addendum.

## M13 — Picker-driven controls & live plan introspection
- Unified bottom picker panel (↑/↓ · ←/→ paging · enter · esc) with scroll window + "N more" indicators; replaces the static 6-row palette and top-screen model/resume lists.
- `/model` and `/effort` fetch the live plan catalog every open; effort levels come from codex `supported_reasoning_levels` (incl. plan-only levels like `ultra`), accepted without a release.
- New commands: `/provider` (switch keys/subscriptions), `/login` (async browser OAuth from the TUI), `/permissions` (approval/auto/full gate), `/thinking` (show/hide reasoning), `/trace`, `/ps [id|last]`, `/diff [id]`, `/attach`, `/compact` + `/models` aliases, `/exit` prints resume id.
- `auto` permission mode: conservative risky-command patterns still prompt; `full` pairs with `/sandbox`.

## Deferred (Tier 3 — needs live traffic data / explicit approval)
- Sidecar cheap-model router, best-of-N worktree sampling, bandit model selection.
- goja extension host, tree-sitter AST edits, LSP servers in the loop.
- macOS/Windows sandbox equivalents.