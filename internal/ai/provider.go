// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"sync"
	"time"
)

// Capabilities describes what a provider adapter supports. Operations whose
// capability is false return an *UnsupportedError.
type Capabilities struct {
	BrowserLogin       bool `json:"browser_login"`
	APIKeyLogin        bool `json:"api_key_login"`
	DeviceCodeLogin    bool `json:"device_code_login"`
	ConfigDirIsolation bool `json:"config_dir_isolation"`
	NativeStatus       bool `json:"native_status"`
	NativeLogout       bool `json:"native_logout"`
	Interactive        bool `json:"interactive"`
	NonInteractive     bool `json:"non_interactive"`
	Identity           bool `json:"identity"`
	Usage              bool `json:"usage"`
}

// Installation describes a detected provider binary.
type Installation struct {
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	Installed bool   `json:"installed"`
}

// AuthState is a stable, machine-readable authentication state.
type AuthState string

// Authentication states reported by ctx. Only states supported by evidence
// from the provider's own status command are reported.
const (
	StateAuthenticated   AuthState = "authenticated"
	StateUnauthenticated AuthState = "unauthenticated"
	StateExpired         AuthState = "expired"
	StateMismatch        AuthState = "mismatch" // logged in, but not with the expected method
	StateUnknown         AuthState = "unknown"  // never checked
	StateUnsupported     AuthState = "unsupported"
	StateError           AuthState = "error"
)

// AuthStatus is the result of a provider status check.
type AuthStatus struct {
	CheckedAt time.Time  `json:"checked_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	State     AuthState  `json:"auth_status"`
	// Method is the provider's own name for the active auth method.
	Method string `json:"provider_auth_method,omitempty"`
	// Detail explains error, mismatch and unsupported states.
	Detail string `json:"detail,omitempty"`
	// Account identity, filled only when the provider reports it.
	Email            string `json:"email,omitempty"`
	OrgName          string `json:"org_name,omitempty"`
	SubscriptionType string `json:"subscription_type,omitempty"`
}

// Account returns "email (org)" for display, or "" when unknown.
func (s AuthStatus) Account() string {
	switch {
	case s.Email != "" && s.OrgName != "":
		return s.Email + " (" + s.OrgName + ")"
	case s.Email != "":
		return s.Email
	default:
		return s.OrgName
	}
}

// LoginOptions are passed to a provider's native login.
type LoginOptions struct {
	Email    string
	SSO      bool
	Headless bool
}

// Target is everything an adapter needs to act on one profile.
type Target struct {
	Profile *Profile
	// Dir is the profile's configuration directory ("" for native default).
	Dir string
	// Env is the complete child process environment (patch already applied).
	Env []string
}

// Provider is implemented by each AI assistant adapter. Provider-specific
// behaviour lives entirely behind this interface.
type Provider interface {
	Name() string
	DisplayName() string
	Binary() string
	Capabilities() Capabilities

	// Detect reports whether the provider binary is installed. It must be
	// cheap and must not touch any account.
	Detect(ctx context.Context) Installation

	// Environment returns the isolation patch for a profile using dir.
	Environment(p *Profile, dir string) (EnvironmentPatch, error)

	Login(ctx context.Context, t Target, opts LoginOptions) error
	Logout(ctx context.Context, t Target) error
	Status(ctx context.Context, t Target) (AuthStatus, error)
}

// UnsupportedError is returned for an operation a provider cannot perform.
type UnsupportedError struct {
	Provider   string
	Capability string
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s does not support %s", e.Provider, e.Capability)
}

var (
	providersMu sync.RWMutex
	providers   = map[string]Provider{}
)

// Register adds an implemented provider.
func Register(p Provider) {
	providersMu.Lock()
	defer providersMu.Unlock()
	providers[p.Name()] = p
}

// KnownUnimplemented lists AI assistants ctx recognises but has no adapter
// for, with the binary name used to detect them. They are reported by
// 'ctx ai providers' and rejected everywhere else.
var KnownUnimplemented = map[string]string{
	"codex":    "codex",
	"gemini":   "gemini",
	"opencode": "opencode",
	"aider":    "aider",
	"copilot":  "copilot",
}

// GetProvider returns an implemented provider by name.
func GetProvider(name string) (Provider, error) {
	providersMu.RLock()
	p, ok := providers[name]
	providersMu.RUnlock()
	if ok {
		return p, nil
	}
	if _, known := KnownUnimplemented[name]; known {
		return nil, fmt.Errorf("AI provider '%s' is not implemented yet (supported: %s)", name, joinNames(ProviderNames()))
	}
	return nil, fmt.Errorf("unknown AI provider '%s' (supported: %s)", name, joinNames(ProviderNames()))
}

// ProviderNames returns the implemented provider names, sorted.
func ProviderNames() []string {
	providersMu.RLock()
	defer providersMu.RUnlock()
	names := make([]string, 0, len(providers))
	for n := range providers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func joinNames(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	out := names[0]
	for _, n := range names[1:] {
		out += ", " + n
	}
	return out
}

// LookPath finds a binary in PATH; it is a variable so tests can stub it.
var LookPath = exec.LookPath
