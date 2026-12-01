// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

// Package claude implements the Claude Code provider adapter.
//
// Isolation uses Claude Code's documented CLAUDE_CONFIG_DIR: every profile
// has its own directory, which holds its settings, history and login
// (including, on macOS, a Keychain entry keyed to that directory).
// Authentication is delegated entirely to 'claude auth login|status|logout';
// ctx never reads or writes credentials.
package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/vlebo/ctx/internal/ai"
)

// ConfigDirVar is Claude Code's configuration directory variable.
const ConfigDirVar = "CLAUDE_CONFIG_DIR"

// subscriptionMethod is the authMethod 'claude auth status' reports for a
// Claude subscription login.
const subscriptionMethod = "claude.ai"

// statusTimeout bounds a single 'claude auth status' call.
const statusTimeout = 30 * time.Second

// ConflictingVars are removed from every subscription profile environment.
// Per Claude Code's documented precedence each of them either outranks the
// subscription login, reroutes requests (and the subscription token) to
// another endpoint, or makes 'claude auth login' use a token instead of the
// browser, which could sign the profile in to the wrong account.
var ConflictingVars = []string{
	"CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_USE_MANTLE",
	"CLAUDE_CODE_USE_ANTHROPIC_AWS",
	"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
	"ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_API_KEY",
	"CLAUDE_CODE_OAUTH_TOKEN",
	"CLAUDE_CODE_OAUTH_REFRESH_TOKEN",
	"CLAUDE_CODE_OAUTH_SCOPES",
	"ANTHROPIC_PROFILE",
	"ANTHROPIC_FEDERATION_RULE_ID",
	"ANTHROPIC_ORGANIZATION_ID",
	"ANTHROPIC_WORKSPACE_ID",
	"ANTHROPIC_BASE_URL",
	"ANTHROPIC_CUSTOM_HEADERS",
}

// Claude is the Claude Code adapter.
type Claude struct {
	bin string
}

// New returns the Claude Code adapter.
func New() *Claude { return &Claude{bin: "claude"} }

// Name implements ai.Provider.
func (c *Claude) Name() string { return "claude" }

// DisplayName implements ai.Provider.
func (c *Claude) DisplayName() string { return "Claude Code" }

// Binary implements ai.Provider.
func (c *Claude) Binary() string { return c.bin }

// Capabilities implements ai.Provider.
func (c *Claude) Capabilities() ai.Capabilities {
	return ai.Capabilities{
		BrowserLogin:       true,
		ConfigDirIsolation: true,
		NativeStatus:       true,
		NativeLogout:       true,
		Identity:           true, // when 'claude auth status' reports it
		Interactive:        true,
		NonInteractive:     true,
	}
}

// Detect implements ai.Provider. It runs only 'claude --version'.
func (c *Claude) Detect(ctx context.Context) ai.Installation {
	path, err := ai.LookPath(c.bin)
	if err != nil {
		return ai.Installation{}
	}
	inst := ai.Installation{Path: path, Installed: true}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = ai.EnvironmentPatch{Unset: ConflictingVars}.Apply(os.Environ())
	if out, err := cmd.Output(); err == nil {
		inst.Version = parseVersion(string(out))
	}
	return inst
}

func parseVersion(out string) string {
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// Environment implements ai.Provider.
func (c *Claude) Environment(p *ai.Profile, dir string) (ai.EnvironmentPatch, error) {
	keep := map[string]bool{}
	for _, k := range p.KeepEnv {
		keep[k] = true
	}
	patch := ai.EnvironmentPatch{Set: map[string]string{}}
	for k, v := range p.Env {
		if !ai.ValidEnvName(k) {
			return ai.EnvironmentPatch{}, fmt.Errorf("profile %s: invalid environment variable name %q", p.ID(), k)
		}
		if k == ConfigDirVar {
			return ai.EnvironmentPatch{}, fmt.Errorf("profile %s: %s is managed by ctx and cannot be set in env", p.ID(), ConfigDirVar)
		}
		patch.Set[k] = v
	}
	for _, k := range ConflictingVars {
		if keep[k] {
			continue
		}
		if _, set := patch.Set[k]; set {
			continue
		}
		patch.Unset = append(patch.Unset, k)
	}
	if dir == "" {
		// Native default location: Claude Code's own default applies only
		// when the variable is absent.
		patch.Unset = append(patch.Unset, ConfigDirVar)
	} else {
		patch.Set[ConfigDirVar] = dir
	}
	return patch, nil
}

// LoginFailedError reports a native login that did not complete.
type LoginFailedError struct {
	Err      error
	ExitCode int
}

func (e *LoginFailedError) Error() string {
	if e.ExitCode < 0 {
		return "Claude Code login was interrupted"
	}
	return fmt.Sprintf("Claude Code login did not complete (exit code %d)", e.ExitCode)
}

func (e *LoginFailedError) Unwrap() error { return e.Err }

// Login implements ai.Provider by running 'claude auth login --claudeai'
// attached to the terminal. Claude Code opens the browser and stores the
// resulting credentials in the profile's directory.
func (c *Claude) Login(ctx context.Context, t ai.Target, opts ai.LoginOptions) error {
	path, err := c.lookPath()
	if err != nil {
		return err
	}
	args := []string{"auth", "login", "--claudeai"}
	if opts.Email != "" {
		args = append(args, "--email", opts.Email)
	}
	if opts.SSO {
		args = append(args, "--sso")
	}
	env := t.Env
	if opts.Headless {
		// Print the full sign-in link so it can be opened on another
		// machine (honoured by Claude Code 2.1.330 and later).
		env = ai.EnvironmentPatch{Set: map[string]string{"CLAUDE_CODE_FULL_SIGN_IN_LINK": "1"}}.Apply(env)
	}
	// Login is an interactive terminal UI, so it gets the real stdout.
	return runAttached(ctx, path, args, env, os.Stdout, func(code int, err error) error {
		return &LoginFailedError{ExitCode: code, Err: err}
	})
}

// Logout implements ai.Provider via 'claude auth logout'.
func (c *Claude) Logout(ctx context.Context, t ai.Target) error {
	path, err := c.lookPath()
	if err != nil {
		return err
	}
	// Logout only prints a message; keep ctx's stdout clean for scripts.
	return runAttached(ctx, path, []string{"auth", "logout"}, t.Env, os.Stderr, func(code int, err error) error {
		return fmt.Errorf("claude auth logout failed (exit code %d)", code)
	})
}

// runAttached runs a command on the user's terminal. ctx catches SIGINT
// while waiting (the terminal delivers it to the child too), so it can
// report the outcome. A handled signal, unlike an ignored one, is reset to
// its default in the child, so Ctrl-C still reaches Claude Code.
func runAttached(ctx context.Context, path string, args, env []string, stdout *os.File, fail func(int, error) error) error {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)

	err := cmd.Run()
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fail(exitErr.ExitCode(), err)
	}
	return fail(-1, err)
}

// statusJSON is the documented output of 'claude auth status --json'.
// configDirectory exists since 2.1.268 and loginExpiresAt since 2.1.318.
type statusJSON struct {
	LoggedIn        *bool   `json:"loggedIn"`
	ConfigDirectory *string `json:"configDirectory"`
	LoginExpiresAt  *string `json:"loginExpiresAt"`
	AuthMethod      string  `json:"authMethod"`
	// Account identity. These fields are reported by current Claude Code
	// versions but are not documented, so they are optional: when absent
	// the identity is simply not shown.
	Email            string `json:"email"`
	OrgName          string `json:"orgName"`
	SubscriptionType string `json:"subscriptionType"`
}

// Status implements ai.Provider via 'claude auth status --json'.
func (c *Claude) Status(ctx context.Context, t ai.Target) (ai.AuthStatus, error) {
	now := time.Now().UTC()
	path, err := c.lookPath()
	if err != nil {
		return ai.AuthStatus{CheckedAt: now, State: ai.StateError, Detail: err.Error()}, err
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "auth", "status", "--json")
	cmd.Env = t.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 1 {
			err := fmt.Errorf("'claude auth status' failed: %v", runErr)
			return ai.AuthStatus{CheckedAt: now, State: ai.StateError, Detail: err.Error()}, err
		}
	}
	return InterpretStatus(stdout.Bytes(), t.Dir, now)
}

// InterpretStatus turns 'claude auth status --json' output into an
// AuthStatus. expectedDir is the profile directory ("" for native default).
func InterpretStatus(out []byte, expectedDir string, now time.Time) (ai.AuthStatus, error) {
	st := ai.AuthStatus{CheckedAt: now}
	var js statusJSON
	if err := json.Unmarshal(bytes.TrimSpace(out), &js); err != nil || js.LoggedIn == nil {
		err := errors.New("unsupported Claude Code version: 'claude auth status --json' output was not recognised (upgrade Claude Code)")
		st.State = ai.StateUnsupported
		st.Detail = err.Error()
		return st, err
	}
	st.Method = js.AuthMethod
	if *js.LoggedIn {
		st.Email, st.OrgName, st.SubscriptionType = js.Email, js.OrgName, js.SubscriptionType
	}

	if js.ConfigDirectory != nil && expectedDir != "" && !sameDir(*js.ConfigDirectory, expectedDir) {
		err := fmt.Errorf("isolation check failed: Claude Code used %s instead of %s", *js.ConfigDirectory, expectedDir)
		st.State = ai.StateError
		st.Detail = err.Error()
		return st, err
	}

	if js.LoginExpiresAt != nil && *js.LoginExpiresAt != "" {
		if exp, err := time.Parse(time.RFC3339, *js.LoginExpiresAt); err == nil {
			st.ExpiresAt = &exp
			if *js.LoggedIn && now.After(exp) {
				st.State = ai.StateExpired
				return st, nil
			}
		}
	}

	switch {
	case !*js.LoggedIn:
		st.State = ai.StateUnauthenticated
	case js.AuthMethod == subscriptionMethod:
		st.State = ai.StateAuthenticated
	default:
		st.State = ai.StateMismatch
		st.Detail = fmt.Sprintf("profile expects a Claude subscription login, but Claude Code reports auth method %q", js.AuthMethod)
	}
	return st, nil
}

func sameDir(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	return errA == nil && errB == nil && ra == rb
}

// ErrNotInstalled is returned when the claude binary is missing.
var ErrNotInstalled = errors.New("claude: Claude Code is not installed or not in PATH (see https://code.claude.com/docs)")

func (c *Claude) lookPath() (string, error) {
	path, err := ai.LookPath(c.bin)
	if err != nil {
		return "", ErrNotInstalled
	}
	return path, nil
}
