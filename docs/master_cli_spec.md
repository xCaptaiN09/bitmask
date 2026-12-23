# Next-Gen Coding Agent CLI — Master Merged Spec (v5 — Final Freeze)

> **Status:** Complete, Verified & Deduplicated (Original Blueprint + Claude + Qwen + GLM). Ready for v1 MVP scaffolding in Go.

---

## 1. Core Objective, Real-World Baseline & Rationale

Build a clean-room, open-source coding agent CLI in **Go** that beats **Microsoft FreeHand**, **Codex CLI**, **Claude Code**, and **OpenCode** on **cost-to-green**, **turns-to-green**, and **wasted-token ratio**.

* **Why a Clean-Room CLI (Not a Skill, Hook, or Fork):**
  * *Skills/Hooks fail to move the needle:* JetBrains paired benchmarks measured `caveman` at **-8.5%** (advertised -65%) and `rtk` at **+7.6% higher cost** at low effort / **$\pm 0\%$** at high effort (80% of agent bytes bypass shell hooks; over-compression triggers re-reads).
  * *FreeHand's proof & blind spot:* FreeHand cut OSWorld from `$57.45 -> $9.95`, a 78-page PDF from `9.09M -> 1.16M` tokens, and beat OpenCode (`63.2% @ $3.23` vs `56.8% @ $5.16`), **but dropped 5.1–6.7 points on mid-tier models** (`gpt-6-sol`, `Sonnet 5.5`, `DeepSeek V4.1 Flash`). Our **Guided Mode** must beat Codex and Claude Code, not just FreeHand.
  * *Clean repo vs. fork:* Forking FreeHand (Python, model-mutated `transcript.json`, no sandbox/TUI) or OpenCode (huge TS/Bun monorepo with desktop/VS Code/LSP/server layers) creates more gutting/merge debt than a clean Go repo. Keep both MIT-licensed repos locally as reference folders.
  * *Rattle rejected:* Unmaintained Anthropic research preview (Dec 2026), no package ecosystem, Linux x86-64 AVX2 only, massive proof-script token overhead.
* **Real-World Burn Baseline (Local `ccusage` Logs):**
  * *15-day account (Dec 8–22):* `801.3M` Codex tokens (`777.2M` cached reads \[97.0%\], `21.95M` uncached input \[2.7%\], `2.13M` output \[0.3%\]) = **`$287.97`** (\~₹26.7K) official API equivalent.
  * *All accounts combined (Nov 5–Dec 22):* **`$769.60`** (\~₹71.4K).
  * *Root causes:* `27.8%` Astra usage (`52.6%` of cost in 4 days), `55%` sticky `xhigh` reasoning, heavy plugin/MCP schemas (`@GitHub`, `@Gmail`, `@Canva`, `@Supabase`, `@unified-computer-use`), uncapped tool outputs, and cold-resume cache misses.
* **Economic Reality Check (Claude + GLM):**
  * On Opus 5.6 ($0.05\times$ cache read), $1.5\text{K}$ output tokens cost as much as re-reading $150\text{K}$ cached input. (Note: GLM's illustrative model used $0.1\times$ read, $1.25\times / 2.0\times$ write, $5\times$ frontier, $5\times$ output; always anchor decisions to live provider rate sheets.)
  * Optimize for **wasted output tokens, avoidable round trips, cold cache misses, and failure loops**—not just raw cached input counts.
* **North-Star Metrics (Qwen + GLM):**
  * **Cost-to-Green** & **Turns-to-Green** (p50 / p95), pricing cache writes and output tokens at real multipliers.
  * **Wasted-Token Ratio:** Tokens spent in turns that produced no accepted state change divided by total tokens.
  * **Tokenizer-Relative Reconciliation:** Reconcile local token estimates against provider-reported usage every turn (a 150K thread varies 10–20% across tokenizers).

---

## 2. Core Architectural Invariants

1. **Event-Sourced Session Log (`render(log) -> request`):**
   * Append-only, hash-chained NDJSON event log with content-addressed storage (CAS) deduplication for file versions, inherited secret redaction, and per-branch append files + merge index for concurrent forks.
   * **Prompt Layout Contract (CI Cache Invariant):** Automated CI test asserting `render(log[:n])` is a **byte-exact prefix** of `render(log[:n+1])` for all $n$, and comparing the SHA-256 of the serialized prefix against the last release. Any key-order or schema drift fails the build.
2. **Protocol Boundary Under the TUI:**
   * Headless Go engine speaking **NDJSON / JSON-RPC over stdio**.
   * Bubble Tea v2 TUI, editor extensions, headless CI, and the replay/eval rig all attach as clients.
3. **Immutable Prefix & Frozen Tool Schema:**
   * **Deferred GC is deleted:** Mid-thread prefix edits violate `tool_use`/`tool_result` pairing, trigger `400` errors on Claude 5.6 after thinking blocks (even stripping last turn's telemetry triggers `400`), and fail break-even math ($24 \times (\text{surviving} / \text{cut}) \approx 46$ turns for a 60K cut / 114K surviving; flushing at 200K costs $\sim 250\text{K}$-eq vs $\sim 2\text{K}$ for a handoff). A thread's prefix is **100% immutable**; **Handoff** (or provider-native server-side context editing) is the only compaction path.
   * **Frozen Dispatch Tool:** Never mutate the `tools` array mid-thread (causes `400` on Claude 5.6 and busts cache everywhere). Expose one permanently frozen `invoke(skill, args)` tool; describe dynamic skills in appended text and validate harness-side.
   * **Provider Cache Limits as Data (Verified):**
     * *Anthropic:* Max 4 `cache_control` breakpoints; minimum cacheable prefix is **512 tokens** (Opus 5.6/5.5/5, Sonnet 5.6/5.5, Haiku 5.5, Fable 5–5.2, Mythos 5–5.2), **1,024 tokens** (Opus 4.8, Sonnet 5/4.6), **2,048 tokens** (Opus 4.7), and **4,096 tokens** (Opus 4.6/4.5, Haiku 4.5).
     * *OpenAI:* Minimum **1,024 tokens** for GPT-5.6+.
     * *Cache Warmup Rule:* Cache entries are not readable until the first response starts—any parallel fork must send 1 request first so the rest hit cache.

---

## 3. Auth, Connectors & Policy Guardrails

Keep all auth decoupled behind a clean `Provider` interface so policy changes never break the core CLI:

* **ChatGPT Plus/Pro:** Native OAuth (`/connect`), explicitly supported for external CLIs.
* **Claude Pro/Max:** Direct Anthropic API key. *(Do not wrap `claude` CLI as a dumb transport—it runs Claude Code's own loop.)*
* **Google / Gemini:** Gemini API key + Google AI Ultra OAuth / local CLI auth.
* **Universal OpenAI/Anthropic-Compatible Endpoints:** DeepSeek, Qwen, Z.ai, OpenRouter, Ollama, and custom relays.
  * **Endpoint Fingerprinting (GLM):** Fingerprint each relay on connect (tool-call serialization, streaming chunking, usage reporting) and pin a behavior profile instead of trusting the label.
* **Failover Profiles & Health Ledger (Original + Claude + GLM):** Seamless `/handoff` from subscription to **API keys or alternate providers** when limits hit, backed by a dynamic health ledger tracking observed time-to-limit rather than hardcoded 5-hour windows. *(Avoid rotating multiple ChatGPT accounts to bypass caps—violates OpenAI ToS.)*

---

## 4. Proven Ideas to Steal from Existing CLIs

| Source CLI | Mechanism to Adopt |
| :--- | :--- |
| **Microsoft FreeHand** | \~200-word (\~350-token) runtime-only base prompt, single Bash tool for frontier models, model-chosen command timeouts, per-turn token/cost/time meter. |
| **Pi** | 4-tool minimal core (`bash`, `read`, `edit`, `write`), zero built-in MCP/plan bloat, hot-reloading extensions (via `goja` JS or WASM in Go). |
| **oh-my-pi** | **Hash-anchored edits** (61% fewer output tokens on Grok 4 Fast). |
| **Claude Code** | Strict prefix-cache discipline (`tools -> system -> messages`), explicit `cache_control` breakpoints, isolated subagents returning summaries. |
| **Codex CLI** | OS-level sandboxing (`read-only`, `workspace-write`, `full-access`) enforced by harness, not prompt rules. |
| **Aider** | Git-native per-turn checkpoints (instant rollback), Architect/Editor model splitting. |
| **Amp** | Directory/glob-scoped `AGENTS.md` and explicit thread handoffs instead of blind auto-compaction. |

---

## 5. Unified Novel Mechanisms (Deduplicated & Contradictions Resolved)

### A. Context, Caching & Cost Control

1. **Break-Even Ledger (Claude):** Price every cache-affecting action (handoff, model switch, subagent, spill, keepalive, 1-hour TTL) from live provider rates and predicted remaining turns. Execute only if the math pays off.
2. **Duration-Aware Runner, Keepalive Heartbeat & Prefix-Affinity (Claude + Qwen + GLM):**
   * Learn command runtimes locally. When a command will outlive the cache TTL, use the Break-Even Ledger to choose **keepalive**, **1-hour TTL**, or **cold miss** (on Claude 5.6, keepalive pings beat a rewrite for waits up to \~1.5 hours; on a 150K thread, 3 pings over a 12-min build save \~105K units vs. cold re-read).
   * *Guardrails:* API-key profiles only (disabled on subscriptions to protect quotas), minimum-thread threshold, hard spend cap, bounded ping count, and auto-stop on user idle.
   * Set OpenAI `prompt_cache_key` to a stable hash of the immutable prefix.
   * **Shared-Prefix Subagents:** Give all subagents a byte-identical `system + tools` preamble and put their role in the **tail message** (5 scouts = 1 cache write + 5 cheap suffixes).
3. **Warm / Deterministic Smart Handoff & TUI Guard (Original + Claude + Qwen + GLM):**
   * TUI displays `CACHE: WARM (3m 40s)` and `CTX: 184K / 272K`.
   * *Trigger (Resolved):* Never hand off blindly just to dodge a price cliff; let the **Break-Even Ledger** + **window/attention pressure** (or cold resume on a large thread) trigger a 1-keystroke Smart Handoff.
   * Build the \~2K state packet (`git diff`, touched files, key decisions, next step + event-log ref) **while the cache is warm**, **deterministically from the event log**, or via the **local sidecar** (never pay frontier rates to read 150K cold just to summarize it).
4. **Attention-Optimal Tail Working Set (Qwen):**
   * Append a \~300-token working set at the tail of every turn: current goal, 3–8 active symbols (`file:line`), last error signature, banned strategies, and acceptance command **last** (strongest instruction adherence, zero cache busting).
5. **Harness World-Model & Filesystem Delta Digest (Qwen + GLM):**
   * Native file watcher (`inotify`/`FSEvents`/`ReadDirectoryChangesW`) maintains ground-truth state (file hashes, git status, diagnostics, test status, sandbox denials) and appends a 30–150 token delta per turn.
   * Intercept `ls`, `pwd`, `git status`, `git diff --stat`, and known-file `cat` and answer from the state model.
   * Translate OS sandbox `EACCES`/`EPERM` into one explicit line (`write denied: outside workspace; sandbox=workspace-write`).
6. **Pre-Flight Context Budget Quotes & Cost Admission Control (Qwen + GLM):**
   * Before injecting large payloads (adaptive threshold, \~5K default), return a \~50-token quote with directly executable cheaper alternatives (symbols-only 1.2K, targeted lines 600). Advisory for frontier models; hard gate for mid-tier models.
   * Price every tool call pre-execution; refuse or auto-downgrade calls exceeding remaining task budget with a 1-line notice.
7. **Secret Interception at the Context Boundary (GLM):**
   * Scan every tool result before it enters history (`sk-`, `ghp-`, `AKIA`, PEM, `.env`, high-entropy strings vs. allowlist). Replace matches with stable per-project handles (`$SEC:stripe_live_1`) stored in the OS keychain and re-expand transparently on command execution. Report every substitution in the TUI with a 1-key veto for false positives.

### B. Code Understanding, Editing & Output-Token Reduction

 8. **Type-Closure Slicing & Compiler-in-the-Loop Delta Diagnostics (Qwen + Claude + GLM):**
    * Use LSP / build-system graphs (`compile_commands.json` via `bear -- make` for kernel trees, `go list -deps`, `tsc`, `jdtls`) to pull exact \~300–800 token program slices (symbol body + 1-hop referenced signatures + callers if signature changed).
    * After every edit, run incremental typecheck (`tsc --noEmit`, `cargo check`, `go vet`, `clangd`, `pyright`) *before* returning the tool result; inject only **delta diagnostics** (`"typecheck clean"` = 5 tokens) and elide pre-existing issues.
    * **Error-Driven Prefetch (Claude):** Attach symbol definitions named by the first causal compiler error into that same tool result.
 9. **Symbol/AST/Hash-Anchored Edits, Native LSP Refactors & Scaffolds (Qwen + Claude + GLM):**
    * Address edits by symbol path (`documentSymbol` / tree-sitter fallback) + 12-char content hash; send only the new body (\~50% fewer output tokens, zero whitespace apply failures).
    * Expose **native LSP refactors** (rename symbol, add import, extract function) as single harness ops across all files.
    * Harness runs formatter and returns the **normalized diff**; deterministic `scaffold` commands generate boilerplate (\~15 output tokens vs. 400).
10. **Progressive-Fidelity Tool Contracts, Structured Paging & Local Sidecar (Original + Claude + Qwen + GLM):**
    * Read tools expose `signature | skeleton | slice | full`, defaulting to cheapest level.
    * **Context- & Tier-Scaled Paging:** At 150K context, a 4KB spill needs \~300 later turns to recoup one read-back turn (vs. \~40 turns for 16KB). Scale spill thresholds dynamically with context size and model tier; store spill logs **outside the git repo** (OS temp dir) so `git add -A` never commits them.
    * Use **tool-aware structured extractors** (`go test -json`, `cargo --message-format=json`, `tsc --pretty false`, `jest --json`, `pytest --tb=short`, frame-aware stack traces, `jq` field maps) plus an explicit `out(path, query)` affordance.
    * **Optional Local Sidecar (3–8B `llama.cpp` server, or 0.6–1.5B Q4 on CPU):** Handles log classification (`pass | known-benign | real-failure`), handoff state packets, commit messages, and speculative turn drafts—always behind deterministic extractors first, with local structural verification heuristics and a main-model re-compaction escape hatch.
    * **Residency-Tracked File Deduplication:** Put `view`/`edit` shims on `PATH` in Bash mode so `cat`/`sed` don't bypass tracking. Key dedup on `(path, hash, range, fidelity)`, invalidate on harness edits, git ops, and formatter runs. Emit a stub **only** while the original block is resident in active context, and include a \~200-token structural skeleton + `raw` flag affordance.

### C. Verification, Failure Recovery & Speculation

11. **Executable Acceptance Oracle, Baseline-Delta & Test-Impact Analysis (Claude + Qwen):**
    * Require a machine-checkable definition of done before editing; the **harness** decides completion.
    * **Baseline Triage:** Snapshot pre-existing failing tests/diagnostics at session start and report only deltas.
    * **Test-Impact Analysis:** Map `test -> source` coverage once and run only impacted tests per edit (10–50x reduction).
    * **Blast-Radius Check (Claude):** Surface untouched callers/references when a signature or return path changes before allowing `"done"`.
    * **Completion Gate (Claude):** Reject `"done"` if edits are newer than the last green check or tests were deleted/skipped/weakened.
12. **Typed Progress Breaker with Fingerprinted Strategy Bans (Claude + Qwen + GLM — Resolved Sequence):**
    * Normalize and hash `(error_signature, file, edit_shape)` on **failure content** (not test identity, so flakes don't trip it) and track failing test counts per cycle. Always keep the raw error adjacent to the fingerprint.
    * *2nd repeat:* Inject compressed diffs of prior attempts + hard-block that edit class + strategy ban (e.g., 2x same assertion -> force reading the test file; module-not-found -> ban code edits, force env check).
    * *3rd repeat (Resolved Sequence):* (1) Restore best git checkpoint and retry in a fresh subagent/context with the tried-and-failed list (or Best-of-N worktrees if budget allows); (2) if that still fails, halt and surface the evidence pack to the user.
13. **Speculative Turn Drafting, Plan Forks & Test-Judged Best-of-N (Claude + Qwen + GLM):**
    * **Speculative Turn Drafting (GLM):** Local/cheap sidecar drafts the next mechanical action as a diff; frontier approves/patches with \~12 output tokens (\~95% output-token cut). Disabled for $N$ turns after 2 consecutive rejections; unverified drafts never enter history.
    * **Verifier-Ranked Plan Forks (Qwen):** Fork $N$ short plans (\~200 output tokens) off a shared cached prefix ($\text{cost} \approx \text{prefix} \times 0.1 \times N + \text{divergence}$), rank statically (symbol/file/command exist), cancel losers immediately via Go `context`.
    * **Test-Judged Best-of-N (Claude):** When the Progress Breaker trips, send 1 fork first to warm the cache, then fork 2–3 attempts into `git worktree`s and keep whichever passes tests.
14. **Evidence-Backed, Hash-Expiring Repo Facts (Claude + Qwen):**
    * Store verified build commands, flaky tests, and toolchain gotchas with provenance hashes (command output hash + source file hashes). Auto-expire when source files change; inject \~300 tokens keyed by repo HEAD.

### D. Routing, Replay, Eval CI & Sandboxing

15. **Adaptive Harness Tiering & Fresh-Thread Escalation (Corrected for Provider Cache Rules):**
    * Lock harness mode per thread: *Frontier Mode* (\~350-token prompt + single Bash tool) vs. *Guided Mode* (4-tool core + structured diff + LSP/AST slicing). Never swap `tools` mid-thread.
    * **Cross-Model Escalation (`!astra`):** Re-billing a 100K–150K prefix across models costs **40x–100x** more than a fresh 2K–3K subagent. Always run cross-model escalation in a fresh subagent/thread with a \~2K handoff packet (or gate manual main-thread switches behind an explicit UI cost confirmation). Gate auto-escalation behind baseline triage and log every decision.
    * **Effort Escalation (`!xhigh`):** **Provider-dependent, NOT universally cache-safe.** Cache-safe on OpenAI GPT-5.6+; on Anthropic, changing top-level `output_config.effort` invalidates the message cache (only models supporting mid-conversation effort via appended empty system message preserve it). Encode this per-model in the provider capability table.
16. **Machine-Validated Scout -> Surgeon Firewall (Original + GLM):**
    * Cheap scout explores repo and returns a \~500-token `file:line` map.
    * Harness **machine-validates** every entry (path exists, symbol resolves, line in range) and stamps coverage + freshness via the filesystem delta digest before injecting into the main thread.
17. **Per-Repo Bandit Router with Shadow Parity (Qwen):**
    * Shadow-run \~1% of turns on cheap models, grade with the acceptance oracle, and shift traffic per task class per repo only when parity is proven.
18. **Event-Sourced Record/Replay, Counterfactual Policy Re-Costing & Eval CI (Claude + Qwen + GLM):**
    * Record every tool call as `(args_hash -> result, volatile_flag)` + per-request usage logs for crash resume, zero-latency deterministic replay, turn-level forking, and **offline counterfactual re-costing** of harness policies before live benchmarking.
    * Ship an `eval` command running golden tasks (with held-out set + pinned containers, small matrix per commit, full matrix nightly) across frontier + mid-tier models; fail CI on accuracy, cache-hit ratio, or token regressions. *(Replaces contaminated SWE-bench Verified.)*
19. **Zero-Token OS Sandbox + Cached Confirmation Gate (Original + GLM):**
    * Enforce filesystem/network boundaries via Linux Landlock (`go-landlock`) / `bwrap` / macOS Seatbelt.
    * For environments where OS sandboxes are unavailable (Windows, hardened kernels), provide a frictionless confirmation gate that caches per-command approvals by command-line hash.

---

## 6. Strict Anti-Patterns (What to Avoid)

* 10K–15K system prompts and preset workflows.
* Always-on MCP servers / global plugin schemas in Turn 1, or mutating the `tools` array mid-thread.
* Dynamic data (timestamps, live meters, git status) in Message 0.
* Mid-session prefix edits / Deferred GC flushes / blind auto-compaction.
* Mid-thread cross-model switches (or assuming effort switches are cache-safe on Anthropic).
* Lossy shell-output compression hooks (`rtk`-style) or naive `head/tail + grep` paging.
* Bare `"unchanged since turn #N"` stubs without residency tracking and structural line anchors.
* Hardcoded short command timeouts (30s) or sticky global model/effort mutations.
* Storing temp spill files inside the git repository.

---

## 7. Stack Decision: Go Wins (3-to-1 Consensus)

| Stack | Verdict | Rationale |
| :--- | :--- | :--- |
| **Go (Original + Qwen + GLM)** | **LOCKED IN** | Goroutines + `context.Context` fit speculative SSE cancellation, LSP JSON-RPC, watchers, and keepalives natively. `encoding/json` struct field order gives deterministic prefix serialization by construction. Single static binary (\~15ms startup, 30–60MB RAM), `bubbletea/v2` TUI, `go-landlock`, pure-Go `gotreesitter` (or `wazero` WASM), and `goja`/WASM for sandboxed Pi-style extensions. |
| **TypeScript / Bun (Claude)** | Runner-up | Fast demo via Pi (`pi-ai`, `pi-agent-core`, `pi-tui`) + Rust N-API (`oh-my-pi` style), but 150–300MB RAM and mutable-object prefix drift risk. |
| **Rust** | Defer | Best end-state memory/sandbox ceiling, but borrow-checker and compile-time tax slow down Year 1 harness iteration. |

---

## 8. Complete Delivery Roadmap (All 19 Mechanisms Slotted)

* **Week 1 Foundation (v1 MVP):** Headless Go engine (NDJSON/JSON-RPC over stdio), Bubble Tea v2 skeleton, event-sourced NDJSON session log + CAS, 2 providers (OpenAI-compatible + Anthropic-compatible) with capability tables & `prompt_cache_key`, 4-tool core + frozen `invoke(skill, args)`, Prompt Layout Contract + byte-exact prefix CI, and 5-task record/replay `eval` CI.
* **Tier 1 (High-Certainty Cost & Accuracy Wins):** Break-Even Ledger + counterfactual usage-log re-costing, Duration-Aware Runner + Keepalive Heartbeats, Warm/Deterministic Smart Handoff + TUI `CACHE`/`CTX` guard, Compiler-in-the-Loop Delta Diagnostics + Error-Driven Prefetch, Filesystem Delta Digest + orientation interception, Baseline Triage + Completion Gate.
* **Tier 2 (Spend Discipline, Safety & Precision):** Symbol/AST/Hash-Anchored Edits + Native LSP Refactors + Scaffolds, Typed Progress Breaker + Fingerprinted Strategy Bans, Pre-Flight Budget Quotes + Cost Admission Control, Context-Scaled Structured Paging + Residency-Tracked Dedup (`view`/`edit` PATH shims), Secret Interception at Context Boundary, Machine-Validated Scout -> Surgeon Firewall, Blast-Radius Check + Test-Impact Analysis, Zero-Token OS Sandbox + Cached Confirmation Gate, Evidence-Backed Hash-Expiring Repo Facts.
* **Tier 3 (Maximum Upside):** Speculative Turn Drafting, Verifier-Ranked Plan Forks & Test-Judged Best-of-N (`git worktree`), Event-Sourced Turn Forking, Optional Local `llama.cpp` Sidecar, Per-Repo Bandit Router with Shadow Parity, `goja`/WASM Extension Host.

---

## 9. Strict v1 MVP Cut (Start Coding Here)

Do **not** build all 19 mechanisms in v1. Ship this tight vertical slice first so we can measure real `cost-to-green` and `cache-hit %` against Codex CLI and FreeHand within 2 weeks:

1. **Engine + Protocol:** Go binary with headless NDJSON/JSON-RPC stdio engine + minimal Bubble Tea v2 TUI (streaming markdown, diff view, live `CACHE` / `CTX` / `$` meter bar).
2. **Event Log & Prefix CI:** Append-only NDJSON session log (`render(log) -> request`) + CI test proving byte-exact prefix stability across turns.
3. **2 Providers + Auth:** OpenAI-compatible (with ChatGPT OAuth + API key + `prompt_cache_key`) and Anthropic-compatible (API key + explicit `cache_control` breakpoints + per-model capability table).
4. **Adaptive Core Tools:** Frontier Mode (1 Bash tool with model-chosen timeout) & Guided Mode (4-tool core: `bash`, `read`, `edit`, `write`) + frozen `invoke` dispatch stub.
5. **Minimal Safety & Paging:** OS temp-dir spill for huge outputs (>16KB) + cached command confirmation gate.
6. **Eval Rig:** Record/replay harness with 5 real coding tasks from your own repos so every Tier 1 feature is proven by numbers, not vibes.