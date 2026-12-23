package auth

import "strings"

// AccountInfo describes the stored login for display in /status.
type AccountInfo struct {
	LoggedIn bool
	Email    string
	Plan     string
	Until    string
	Project  string
}

// Describe reads local credential metadata (no network) for provider.
func Describe(provider string) AccountInfo {
	s, err := Load()
	if err != nil {
		return AccountInfo{}
	}
	c, ok := s.Get(provider)
	if !ok || c.AccessToken == "" {
		return AccountInfo{}
	}
	info := AccountInfo{LoggedIn: true, Email: c.Email, Project: c.ProjectID}
	switch provider {
	case "codex":
		if info.Email == "" {
			info.Email = jwtClaim(c.IDToken, "email")
		}
		info.Plan = jwtClaim(c.IDToken, "chatgpt_plan_type")
		info.Until = jwtClaim(c.IDToken, "chatgpt_subscription_active_until")
		if info.Plan == "" {
			info.Plan = "chatgpt"
		}
	case "antigravity":
		if info.Email == "" {
			info.Email = jwtClaim(c.IDToken, "email")
		}
		info.Plan = "antigravity"
	}
	return info
}

// PlanLabel renders a compact plan string for status output.
func (a AccountInfo) PlanLabel(provider string) string {
	if !a.LoggedIn {
		return ""
	}
	p := strings.TrimSpace(a.Plan)
	if p == "" {
		p = provider
	}
	return p
}