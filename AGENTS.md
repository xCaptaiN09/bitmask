# bitmask — Hard Invariants

Canonical spec: `docs/master_cli_spec.md`. Scope: v1 MVP + approved Tier 1/2 expansion (agent context, checkpoints, sandbox, redaction, providers/OAuth, efficiency engine, subagents, MCP, fork) + product polish. Tier 3 experiments (sidecar, best-of-N, bandit router, extension host) remain unapproved.

## Build & Serialization
- Pure Go, `CGO_ENABLED=0`, single static binary.
- Use explicit Go structs with `encoding/json` — never `map[string]any` for serialized prompt, tool, or protocol wire payloads.
- Compact `json.RawMessage` inputs without reordering keys; use `SetEscapeHTML(false)`.

## Prompt Cache & Session Log
- Event log (`internal/session`) is append-only, hash-chained NDJSON; every API request is a pure projection `Render(log)`.
- Never mutate message history, system prompt, or `tools` mid-thread. Handoff is the only compaction path.
- Never put timestamps, git status, `session_id`, `repo_path`, or live counters into Message 0 / rendered wire JSON.
- Keep `tools` frozen per mode (`frontier`: `bash` + `invoke`; `guided`: `bash`, `read`, `edit`, `write` + `invoke`) and pinned by SHA-256 tests.
- Replay `thinking` (with `signature`) and `redacted_thinking` blocks verbatim.
- Byte-exact prefix CI (`render(log[:n])` prefix of `render(log[:n+1])` + golden SHA-256) must stay green.

## Tools, Safety & TUI
- Disk spills live strictly outside the git repo (`os.TempDir()/bitmask-spill/<session-id>/`).
- `read` dedup stubs only when the prior full read is still resident and live disk SHA-256 matches; `raw: true` bypasses.
- `bash` runs in its own process group (`Setpgid: true`), kills `-pgid` on timeout/cancel, and enforces the cached command-hash confirmation gate (explicit bypass for headless/eval).
- TUI uses `charm.land/bubbletea/v2`, `charm.land/lipgloss/v2`, and `charm.land/bubbles/v2` (not v1 `github.com/charmbracelet/...`).

## Verification
- Run `CGO_ENABLED=0 go test -v ./... && CGO_ENABLED=0 go vet ./...` before marking any milestone complete.
