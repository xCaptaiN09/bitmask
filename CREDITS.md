# Credits

bitmask is an independent implementation. The following open-source projects
informed specific interoperability details; no source code was copied verbatim
except where noted.

## openai/codex (Apache-2.0)

- ChatGPT OAuth flow shape: public client registration
  (`app_EMoamEEZ73f0CkXaXp7hrann`), `auth.openai.com` authorize/token endpoints,
  PKCE S256 with a localhost callback, and the `codex_cli_simplified_flow`
  authorize parameter.
- ChatGPT backend Responses API contract: `chatgpt.com/backend-api/codex/responses`,
  `store:false` with `include:["reasoning.encrypted_content"]`, `prompt_cache_key`,
  and the `response.*` SSE event family.
- The `originator: codex_cli_rs` header value is sent for backend compatibility.

## NoeFabris/opencode-antigravity-auth (MIT)

- Antigravity Google OAuth client registration and scopes, the
  `localhost:51121/oauth-callback` redirect, and the
  `daily-cloudcode-pa.googleapis.com` Code Assist gateway contract
  (`v1internal:streamGenerateContent`, `loadCodeAssist`, request envelope,
  Hub User-Agent format).
- API behavior reference: `docs/ANTIGRAVITY_API_SPEC.md` in that repository.

## simonw/llm-openai-via-codex (Apache-2.0)

- Confirmed the ChatGPT token refresh grant shape and JWT account-id claim path.

## Charm (MIT)

- TUI runtime: `charm.land/bubbletea/v2`, `charm.land/bubbles/v2`,
  `charm.land/lipgloss/v2`.

## opencode (MIT)

- General UX inspiration for the setup wizard flow and provider preset model.

All trademarks and subscription plans referenced belong to their respective
owners. bitmask is not affiliated with OpenAI, Google, or Anthropic.