package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// AuthProvider applies credentials to outbound HTTP requests so OAuth or token
// refresh can plug in later without modifying provider SSE clients.
type AuthProvider interface {
	Apply(ctx context.Context, req *http.Request) error
}

// NoAuth leaves requests unauthenticated (for local endpoints such as Ollama).
type NoAuth struct{}

// Apply is a no-op.
func (NoAuth) Apply(context.Context, *http.Request) error {
	return nil
}

// StaticHeaderAuth sets a fixed header name and value on each request.
type StaticHeaderAuth struct {
	Header string
	Value  string
}

// Apply writes the configured header.
func (a StaticHeaderAuth) Apply(_ context.Context, req *http.Request) error {
	if strings.TrimSpace(a.Header) == "" {
		return fmt.Errorf("auth header name must not be empty")
	}
	if strings.TrimSpace(a.Value) == "" {
		return fmt.Errorf("auth credential for %s is empty", a.Header)
	}
	req.Header.Set(a.Header, a.Value)
	return nil
}

// EnvHeaderAuth resolves an API key from an environment variable on each request.
type EnvHeaderAuth struct {
	Header string
	EnvVar string
	Prefix string
}

// Apply reads EnvVar from the environment and sets Header.
func (a EnvHeaderAuth) Apply(_ context.Context, req *http.Request) error {
	val := strings.TrimSpace(os.Getenv(a.EnvVar))
	if val == "" {
		return fmt.Errorf("missing API key in env var %s", a.EnvVar)
	}
	req.Header.Set(a.Header, a.Prefix+val)
	return nil
}

// NewAnthropicAPIKeyAuth sets x-api-key directly.
func NewAnthropicAPIKeyAuth(key string) AuthProvider {
	return StaticHeaderAuth{Header: "x-api-key", Value: key}
}

// NewAnthropicEnvAuth reads an Anthropic API key from envVar.
func NewAnthropicEnvAuth(envVar string) AuthProvider {
	return EnvHeaderAuth{Header: "x-api-key", EnvVar: envVar}
}

// NewBearerAPIKeyAuth sets Authorization: Bearer <token>.
func NewBearerAPIKeyAuth(token string) AuthProvider {
	return StaticHeaderAuth{Header: "Authorization", Value: "Bearer " + token}
}

// NewBearerEnvAuth reads a bearer token from envVar.
func NewBearerEnvAuth(envVar string) AuthProvider {
	return EnvHeaderAuth{Header: "Authorization", EnvVar: envVar, Prefix: "Bearer "}
}
