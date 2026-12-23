package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// pkce holds one S256 code challenge pair.
type pkce struct {
	verifier  string
	challenge string
}

func newPKCE() (pkce, error) {
	buf := make([]byte, 64)
	if _, err := rand.Read(buf); err != nil {
		return pkce{}, err
	}
	v := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(v))
	return pkce{verifier: v, challenge: base64.RawURLEncoding.EncodeToString(sum[:])}, nil
}

func randomState() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// LoginOptions configures a browser OAuth flow. OnURL, when set, receives the
// sign-in URL instead of printing it to stdout (used by the TUI/engine).
type LoginOptions struct {
	OpenBrowser bool
	OnURL       func(string)
}

// callbackResult carries the authorization code back from the browser.
type callbackResult struct {
	code string
	err  error
}

// runCallbackServer listens on 127.0.0.1:port at path, opens authURL in the
// browser, and waits for the provider redirect. Returns the authorization code.
func runCallbackServer(ctx context.Context, port int, path, authURL string, opts LoginOptions) (string, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", fmt.Errorf("cannot bind callback port %d (another login running?): %w", port, err)
	}
	defer ln.Close()

	resCh := make(chan callbackResult, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			q := r.URL.Query()
			if e := q.Get("error"); e != "" {
				desc := q.Get("error_description")
				resCh <- callbackResult{err: fmt.Errorf("login denied: %s %s", e, desc)}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(w, "<html><body style='font-family:sans-serif'><h3>bitmask: sign-in failed</h3><p>You can close this tab.</p></body></html>")
				return
			}
			code := q.Get("code")
			if code == "" {
				resCh <- callbackResult{err: fmt.Errorf("callback missing authorization code")}
				http.Error(w, "missing code", http.StatusBadRequest)
				return
			}
			resCh <- callbackResult{code: code}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html><body style='font-family:sans-serif;background:#0f1115;color:#e6e6e6;display:flex;align-items:center;justify-content:center;height:100vh'><div style='text-align:center'><h2>&#9639; bitmask</h2><p>Signed in. Return to your terminal — you can close this tab.</p></div></body></html>")
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	if opts.OnURL != nil {
		opts.OnURL(authURL)
	} else {
		fmt.Printf("Opening browser for sign-in...\nIf it does not open, visit:\n%s\n\n", authURL)
	}
	if opts.OpenBrowser {
		openURL(authURL)
	}

	select {
	case res := <-resCh:
		return res.code, res.err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(5 * time.Minute):
		return "", fmt.Errorf("login timed out after 5 minutes")
	}
}

func openURL(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}

// tokenResponse is the shared OAuth token endpoint payload.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func postForm(ctx context.Context, endpoint string, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return doTokenRequest(req)
}

func postJSON(ctx context.Context, endpoint string, body []byte) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return doTokenRequest(req)
}

func doTokenRequest(req *http.Request) (tokenResponse, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return tokenResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, err
	}
	var tr tokenResponse
	if err := json.Unmarshal(raw, &tr); err != nil {
		return tokenResponse{}, fmt.Errorf("token endpoint HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	if resp.StatusCode != http.StatusOK || tr.Error != "" {
		msg := tr.ErrorDesc
		if msg == "" {
			msg = tr.Error
		}
		if msg == "" {
			msg = truncate(string(raw), 300)
		}
		return tokenResponse{}, fmt.Errorf("token endpoint HTTP %d: %s", resp.StatusCode, msg)
	}
	return tr, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// jwtClaim extracts a top-level or nested string claim from a JWT payload
// without verifying the signature (used only for local account metadata).
func jwtClaim(token, key string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]json.RawMessage
	if err := json.Unmarshal(raw, &claims); err != nil {
		return ""
	}
	if v, ok := claims[key]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
	}
	// OpenAI nests auth claims under https://api.openai.com/auth.
	if v, ok := claims["https://api.openai.com/auth"]; ok {
		var nested map[string]json.RawMessage
		if json.Unmarshal(v, &nested) == nil {
			if nv, ok := nested[key]; ok {
				var s string
				if json.Unmarshal(nv, &s) == nil {
					return s
				}
			}
		}
	}
	return ""
}

func jwtExpiry(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return 0
	}
	return claims.Exp
}