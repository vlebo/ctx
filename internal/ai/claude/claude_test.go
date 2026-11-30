// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vlebo/ctx/internal/ai"
	"github.com/vlebo/ctx/internal/ai/aitest"
)

func TestMain(m *testing.M) {
	aitest.MaybeRunMock()
	os.Exit(m.Run())
}

// installMock puts the mock claude first in PATH for this test.
func installMock(t *testing.T) (recordDir string) {
	t.Helper()
	bin := t.TempDir()
	if err := aitest.Install(bin); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("GORACE", "atexit_sleep_ms=0") // the mock is this (race-built) test binary
	t.Setenv("GOCOVERDIR", t.TempDir())     // and may be built with -cover
	recordDir = t.TempDir()
	t.Setenv(aitest.EnvRecordDir, recordDir)
	return recordDir
}

func profile(name string) *ai.Profile {
	return &ai.Profile{Provider: "claude", Name: name, AuthMethod: ai.AuthSubscription}
}

func target(t *testing.T, c *Claude, p *ai.Profile, dir string, base []string) ai.Target {
	t.Helper()
	patch, err := c.Environment(p, dir)
	if err != nil {
		t.Fatal(err)
	}
	return ai.Target{Profile: p, Dir: dir, Env: patch.Apply(base)}
}

func TestEnvironment(t *testing.T) {
	c := New()
	p := profile("company")
	patch, err := c.Environment(p, "/cfg/company")
	if err != nil {
		t.Fatal(err)
	}
	if patch.Set[ConfigDirVar] != "/cfg/company" {
		t.Errorf("CLAUDE_CONFIG_DIR = %q", patch.Set[ConfigDirVar])
	}
	for _, v := range ConflictingVars {
		if !slices.Contains(patch.Unset, v) {
			t.Errorf("%s not unset", v)
		}
	}
	// Unrelated variables are never touched.
	for _, v := range []string{"PATH", "HOME", "AWS_PROFILE", "HTTP_PROXY", "CLAUDECODE"} {
		if slices.Contains(patch.Vars(), v) {
			t.Errorf("%s must not be managed", v)
		}
	}

	p.KeepEnv = []string{"ANTHROPIC_BASE_URL"}
	p.Env = map[string]string{"ANTHROPIC_CUSTOM_HEADERS": "X-Team: a", "MY_VAR": "1"}
	patch, _ = c.Environment(p, "/cfg/company")
	if slices.Contains(patch.Unset, "ANTHROPIC_BASE_URL") {
		t.Error("keep_env not honoured")
	}
	if slices.Contains(patch.Unset, "ANTHROPIC_CUSTOM_HEADERS") || patch.Set["ANTHROPIC_CUSTOM_HEADERS"] != "X-Team: a" || patch.Set["MY_VAR"] != "1" {
		t.Errorf("profile env not applied: %+v", patch)
	}

	p.Env = map[string]string{ConfigDirVar: "/elsewhere"}
	if _, err := c.Environment(p, "/cfg/company"); err == nil {
		t.Error("profile env must not override CLAUDE_CONFIG_DIR")
	}
	p.Env = map[string]string{"A;B": "x"}
	if _, err := c.Environment(p, "/cfg/company"); err == nil {
		t.Error("invalid env name accepted")
	}

	native, _ := c.Environment(profile("legacy"), "")
	if _, set := native.Set[ConfigDirVar]; set || !slices.Contains(native.Unset, ConfigDirVar) {
		t.Error("native default profile must unset CLAUDE_CONFIG_DIR")
	}
}

func TestInterpretStatus(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	q := func(s string) string { return `"` + s + `"` }
	tests := []struct {
		name    string
		out     string
		state   ai.AuthState
		wantErr bool
	}{
		{"subscription", `{"loggedIn":true,"authMethod":"claude.ai","configDirectory":` + q(dir) + `}`, ai.StateAuthenticated, false},
		{"logged out", `{"loggedIn":false,"authMethod":"none","configDirectory":` + q(dir) + `}`, ai.StateUnauthenticated, false},
		{"api key", `{"loggedIn":true,"authMethod":"api_key","configDirectory":` + q(dir) + `}`, ai.StateMismatch, false},
		{"helper", `{"loggedIn":true,"authMethod":"api_key_helper"}`, ai.StateMismatch, false},
		{"expired", `{"loggedIn":true,"authMethod":"claude.ai","loginExpiresAt":"2026-01-01T00:00:00Z"}`, ai.StateExpired, false},
		{"not yet expired", `{"loggedIn":true,"authMethod":"claude.ai","loginExpiresAt":"2027-01-01T00:00:00Z"}`, ai.StateAuthenticated, false},
		{"old version without configDirectory", `{"loggedIn":true,"authMethod":"claude.ai"}`, ai.StateAuthenticated, false},
		{"wrong directory", `{"loggedIn":true,"authMethod":"claude.ai","configDirectory":"/somewhere/else"}`, ai.StateError, true},
		{"unrecognised output", `Logged in as someone`, ai.StateUnsupported, true},
		{"missing loggedIn", `{"authMethod":"claude.ai"}`, ai.StateUnsupported, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, err := InterpretStatus([]byte(tt.out), dir, now)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if st.State != tt.state {
				t.Errorf("state = %s, want %s (%s)", st.State, tt.state, st.Detail)
			}
		})
	}
}

func TestStatusLoginLogout_WithMock(t *testing.T) {
	records := installMock(t)
	c := New()
	dirA, dirB := t.TempDir(), t.TempDir()
	base := append(os.Environ(), "ANTHROPIC_API_KEY=must-not-leak", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN=other-account")
	ta := target(t, c, profile("a"), dirA, base)
	tb := target(t, c, profile("b"), dirB, base)
	ctx := context.Background()

	if inst := c.Detect(ctx); !inst.Installed || inst.Version != "9.9.9" {
		t.Errorf("Detect() = %+v", inst)
	}

	st, err := c.Status(ctx, ta)
	if err != nil || st.State != ai.StateUnauthenticated {
		t.Fatalf("Status before login = %+v, %v", st, err)
	}
	if err := c.Login(ctx, ta, ai.LoginOptions{Email: "a@example.com"}); err != nil {
		t.Fatalf("Login() = %v", err)
	}
	if st, _ := c.Status(ctx, ta); st.State != ai.StateAuthenticated {
		t.Errorf("A after login = %s", st.State)
	}
	if st, _ := c.Status(ctx, tb); st.State != ai.StateUnauthenticated {
		t.Errorf("B must not be affected by A's login, got %s", st.State)
	}
	cred, _ := os.ReadFile(filepath.Join(dirA, ".mock-credentials"))
	if !strings.Contains(string(cred), "--claudeai") || !strings.Contains(string(cred), "--email a@example.com") {
		t.Errorf("login args = %q", cred)
	}

	if err := c.Logout(ctx, ta); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.Status(ctx, ta); st.State != ai.StateUnauthenticated {
		t.Errorf("A after logout = %s", st.State)
	}

	recs, err := aitest.ReadRecords(records)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 {
		t.Fatal("no mock records")
	}
	for _, r := range recs {
		if len(r.AuthVarsSeen) > 0 {
			t.Errorf("auth vars leaked to %v: %v", r.Args, r.AuthVarsSeen)
		}
		if r.Args[0] == "auth" && r.ConfigDir != dirA && r.ConfigDir != dirB {
			t.Errorf("auth command ran with config dir %s", r.ConfigDir)
		}
	}
}

func TestLoginFailure_WithMock(t *testing.T) {
	installMock(t)
	t.Setenv(aitest.EnvLoginExit, "3")
	c := New()
	ta := target(t, c, profile("a"), t.TempDir(), os.Environ())
	err := c.Login(context.Background(), ta, ai.LoginOptions{})
	var lf *LoginFailedError
	if !errors.As(err, &lf) || lf.ExitCode != 3 {
		t.Fatalf("expected LoginFailedError(3), got %v", err)
	}
}

func TestStatus_IsolationMismatch_WithMock(t *testing.T) {
	installMock(t)
	t.Setenv(aitest.EnvStatusDir, "/not/the/profile")
	c := New()
	st, err := c.Status(context.Background(), target(t, c, profile("a"), t.TempDir(), os.Environ()))
	if err == nil || st.State != ai.StateError || !strings.Contains(st.Detail, "isolation") {
		t.Errorf("expected isolation error, got %+v %v", st, err)
	}
}

func TestStatus_UnsupportedVersion_WithMock(t *testing.T) {
	installMock(t)
	t.Setenv(aitest.EnvStatusRaw, "Logged in.\n")
	c := New()
	st, err := c.Status(context.Background(), target(t, c, profile("a"), t.TempDir(), os.Environ()))
	if err == nil || st.State != ai.StateUnsupported {
		t.Errorf("expected unsupported, got %+v %v", st, err)
	}
}

func TestNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	c := New()
	if c.Detect(context.Background()).Installed {
		t.Error("Detect found a binary in an empty PATH")
	}
	st, err := c.Status(context.Background(), ai.Target{Profile: profile("a")})
	if !errors.Is(err, ErrNotInstalled) || st.State != ai.StateError {
		t.Errorf("Status() = %+v, %v", st, err)
	}
	if err := c.Login(context.Background(), ai.Target{Profile: profile("a")}, ai.LoginOptions{}); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Login() = %v", err)
	}
}

func TestInterpretStatus_Identity(t *testing.T) {
	now := time.Now()
	st, err := InterpretStatus([]byte(`{"loggedIn":true,"authMethod":"claude.ai","email":"a@example.com","orgName":"Acme","subscriptionType":"max"}`), "", now)
	if err != nil {
		t.Fatal(err)
	}
	if st.Email != "a@example.com" || st.OrgName != "Acme" || st.SubscriptionType != "max" || st.Account() != "a@example.com (Acme)" {
		t.Errorf("identity = %+v", st)
	}
	// Identity is optional: older or future versions may omit it.
	st, _ = InterpretStatus([]byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), "", now)
	if st.State != ai.StateAuthenticated || st.Account() != "" {
		t.Errorf("without identity = %+v", st)
	}
	// A logged-out status never carries identity.
	st, _ = InterpretStatus([]byte(`{"loggedIn":false,"authMethod":"none","email":"stale@example.com"}`), "", now)
	if st.Email != "" {
		t.Errorf("logged-out identity = %+v", st)
	}
}
