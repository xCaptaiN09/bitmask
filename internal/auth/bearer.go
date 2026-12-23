package auth

import (
	"context"
	"net/http"
	"sync"
)

// BearerAuth applies a stored OAuth credential to outbound requests,
// refreshing transparently when the access token is near expiry.
// It satisfies provider.AuthProvider without importing provider.
type BearerAuth struct {
	Provider string
	Refresh  func(ctx context.Context, c Credential) (Credential, error)
	Headers  func(c Credential) map[string]string

	mu   sync.Mutex
	cred *Credential
}

// Apply sets Authorization and provider-specific headers.
func (b *BearerAuth) Apply(ctx context.Context, req *http.Request) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cred == nil {
		s, err := Load()
		if err != nil {
			return err
		}
		c, ok := s.Get(b.Provider)
		if !ok || c.AccessToken == "" {
			return errNotLoggedIn(b.Provider)
		}
		b.cred = &c
	}
	if !b.cred.Valid() {
		if b.Refresh == nil {
			return errNotLoggedIn(b.Provider)
		}
		c, err := b.Refresh(ctx, *b.cred)
		if err != nil {
			return err
		}
		b.cred = &c
	}
	req.Header.Set("Authorization", "Bearer "+b.cred.AccessToken)
	if b.Headers != nil {
		for k, v := range b.Headers(*b.cred) {
			if v != "" {
				req.Header.Set(k, v)
			}
		}
	}
	return nil
}

type notLoggedInError struct{ provider string }

func (e notLoggedInError) Error() string {
	return "not logged in to " + e.provider + "; run: bitmask login " + e.provider
}

func errNotLoggedIn(provider string) error { return notLoggedInError{provider: provider} }