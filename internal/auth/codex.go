package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"
)

// ChatGPT/Codex OAuth constants (public Codex CLI client registration).
// Flow reference: openai/codex (Apache-2.0), codex-rs/login.
const (
	CodexClientID   = "app_EMoamEEZ73f0CkXaXp7hrann"
	CodexIssuer     = "https://auth.openai.com"
	CodexCallbackPort = 1455
	CodexCallbackPath = "/auth/callback"
	CodexScopes     = "openid profile email offline_access api.connectors.read api.connectors.invoke"
)

// LoginCodex runs the ChatGPT PKCE browser flow and stores the credential.
func LoginCodex(ctx context.Context, openBrowser bool) (Credential, error) {
	return LoginCodexWith(ctx, LoginOptions{OpenBrowser: openBrowser})
}

// LoginCodexWith runs the ChatGPT PKCE flow with explicit options.
func LoginCodexWith(ctx context.Context, opts LoginOptions) (Credential, error) {
	p, err := newPKCE()
	if err != nil {
		return Credential{}, err
	}
	state, err := randomState()
	if err != nil {
		return Credential{}, err
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d%s", CodexCallbackPort, CodexCallbackPath)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", CodexClientID)
	q.Set("redirect_uri", redirect)
	q.Set("scope", CodexScopes)
	q.Set("state", state)
	q.Set("code_challenge", p.challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("id_token_add_organizations", "true")
	q.Set("codex_cli_simplified_flow", "true")
	q.Set("originator", "codex_cli_rs")
	authURL := CodexIssuer + "/oauth/authorize?" + q.Encode()

	code, err := runCallbackServer(ctx, CodexCallbackPort, CodexCallbackPath, authURL, opts)
	if err != nil {
		return Credential{}, err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", CodexClientID)
	form.Set("code", code)
	form.Set("redirect_uri", redirect)
	form.Set("code_verifier", p.verifier)
	tr, err := postForm(ctx, CodexIssuer+"/oauth/token", form)
	if err != nil {
		return Credential{}, fmt.Errorf("codex token exchange: %w", err)
	}

	cred := Credential{
		Type:         "oauth",
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		IDToken:      tr.IDToken,
		Expiry:       expiryFrom(tr),
		AccountID:    jwtClaim(tr.IDToken, "chatgpt_account_id"),
		Email:        jwtClaim(tr.IDToken, "email"),
	}
	if cred.AccountID == "" {
		cred.AccountID = jwtClaim(tr.AccessToken, "chatgpt_account_id")
	}
	if err := Save("codex", cred); err != nil {
		return Credential{}, err
	}
	return cred, nil
}

// RefreshCodex refreshes the ChatGPT access token using the stored refresh token.
func RefreshCodex(ctx context.Context, c Credential) (Credential, error) {
	if c.RefreshToken == "" {
		return Credential{}, fmt.Errorf("codex session expired; run: bitmask login codex")
	}
	body, _ := json.Marshal(map[string]string{
		"client_id":     CodexClientID,
		"grant_type":    "refresh_token",
		"refresh_token": c.RefreshToken,
	})
	tr, err := postJSON(ctx, CodexIssuer+"/oauth/token", body)
	if err != nil {
		return Credential{}, fmt.Errorf("codex refresh: %w", err)
	}
	c.AccessToken = tr.AccessToken
	if tr.RefreshToken != "" {
		c.RefreshToken = tr.RefreshToken
	}
	if tr.IDToken != "" {
		c.IDToken = tr.IDToken
		if acct := jwtClaim(tr.IDToken, "chatgpt_account_id"); acct != "" {
			c.AccountID = acct
		}
	}
	c.Expiry = expiryFrom(tr)
	if err := Save("codex", c); err != nil {
		return Credential{}, err
	}
	return c, nil
}

func expiryFrom(tr tokenResponse) int64 {
	if tr.ExpiresIn > 0 {
		return time.Now().Unix() + tr.ExpiresIn
	}
	if tr.AccessToken != "" {
		return jwtExpiry(tr.AccessToken)
	}
	return 0
}