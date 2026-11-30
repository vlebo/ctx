// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/vlebo/ctx/internal/ai/aitest"
)

// secretValue is placed in the environment of every command; it must never
// appear in any output.
const secretValue = "supersecret-ctx-test-value"

// harness runs the real ctx command line (this test binary, see TestMain)
// in an isolated HOME with the mock claude first in PATH.
type harness struct {
	t       *testing.T
	home    string
	bin     string
	records string
	work    string
	cover   string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, home: t.TempDir(), bin: t.TempDir(), records: t.TempDir(), work: t.TempDir(), cover: t.TempDir()}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(h.bin, "ctx")); err != nil {
		t.Fatal(err)
	}
	if err := aitest.Install(h.bin); err != nil {
		t.Fatal(err)
	}
	return h
}

// env is a clean environment: nothing from the developer's session (such as
// a real CLAUDE_CONFIG_DIR or CTX_CURRENT) leaks into the tests.
func (h *harness) env(extra ...string) []string {
	return append([]string{
		"HOME=" + h.home,
		"PATH=" + h.bin + ":/usr/bin:/bin",
		"LANG=C",
		"NO_COLOR=1",
		"DISPLAY=:0", // not headless
		// The race detector sleeps 1s at exit by default; the test binary
		// runs as both ctx and the mock, so skip that wait.
		"GORACE=atexit_sleep_ms=0",
		// With -cover (as in CI) the test binary, run as ctx or the mock,
		// warns on stderr at exit unless GOCOVERDIR is set.
		"GOCOVERDIR=" + h.cover,
		aitest.EnvRecordDir + "=" + h.records,
		"ANTHROPIC_API_KEY=" + secretValue,
	}, extra...)
}

type result struct {
	stdout, stderr string
	code           int
}

func (h *harness) ctx(extraEnv []string, args ...string) result {
	h.t.Helper()
	cmd := exec.Command(filepath.Join(h.bin, "ctx"), args...)
	cmd.Dir = h.work
	cmd.Env = h.env(extraEnv...)
	cmd.Stdin = strings.NewReader("") // never a terminal
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		h.t.Fatalf("ctx %v: %v", args, err)
	}
	r := result{out.String(), errb.String(), code}
	if strings.Contains(r.stdout+r.stderr, secretValue) {
		h.t.Errorf("ctx %v disclosed a secret value:\n%s\n%s", args, r.stdout, r.stderr)
	}
	return r
}

func (h *harness) mustCtx(extraEnv []string, args ...string) result {
	h.t.Helper()
	r := h.ctx(extraEnv, args...)
	if r.code != 0 {
		h.t.Fatalf("ctx %v exited %d\nstdout: %s\nstderr: %s", args, r.code, r.stdout, r.stderr)
	}
	return r
}

func (h *harness) profileDir(name string) string {
	return filepath.Join(h.home, ".config", "ctx", "ai", "claude", name)
}

// runRecords returns mock records of assistant runs (not auth commands)
// made after since.
func (h *harness) runRecords(since time.Time) []aitest.Record {
	h.t.Helper()
	all, err := aitest.ReadRecords(h.records)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []aitest.Record
	for _, r := range all {
		if r.Start.Before(since) || (len(r.Args) > 0 && (r.Args[0] == "auth" || r.Args[0] == "--version")) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func (h *harness) addAndLogin(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		h.mustCtx(nil, "ai", "add", "claude", n, "--no-login", "--description", n+" account")
		r := h.mustCtx(nil, "ai", "login", "claude", n)
		if !strings.Contains(r.stderr, "Authentication successful") {
			t.Fatalf("login %s: %s", n, r.stderr)
		}
	}
}

func TestAIIntegration_RegisterLoginAndStatus(t *testing.T) {
	h := newHarness(t)

	r := h.mustCtx(nil, "ai", "add", "claude", "company", "--no-login", "--description", "Company subscription", "--alias", "claude-company")
	if !strings.Contains(r.stdout, h.profileDir("company")) {
		t.Errorf("add output missing directory:\n%s", r.stdout)
	}
	// Without a terminal and without --no-login, add must not prompt or log in.
	r = h.mustCtx(nil, "ai", "add", "claude", "personal")
	if !strings.Contains(r.stdout, "Log in:  ctx ai login claude personal") {
		t.Errorf("non-interactive add should skip login:\n%s", r.stdout)
	}

	if r := h.ctx(nil, "ai", "add", "claude", "company", "--no-login"); r.code == 0 || !strings.Contains(r.stderr, "already exists") {
		t.Errorf("duplicate accepted: %+v", r)
	}
	if r := h.ctx(nil, "ai", "add", "claude", "other", "--no-login", "--alias", "claude-company"); r.code == 0 {
		t.Error("duplicate alias accepted")
	}
	if r := h.ctx(nil, "ai", "add", "claude", "other", "--no-login", "--alias", "sh"); r.code == 0 || !strings.Contains(r.stderr, "shadow") {
		t.Errorf("alias shadowing /bin/sh accepted: %+v", r)
	}
	if r := h.ctx(nil, "ai", "add", "codex", "x", "--no-login"); r.code == 0 || !strings.Contains(r.stderr, "not implemented") {
		t.Errorf("unimplemented provider accepted: %+v", r)
	}
	if r := h.ctx(nil, "ai", "add", "claude", "x", "--auth", "api_key"); r.code == 0 {
		t.Error("api_key auth accepted")
	}
	for _, bad := range []string{"../evil", "a;touch PWNED", "$(touch PWNED)", "default"} {
		if r := h.ctx(nil, "ai", "add", "claude", bad, "--no-login"); r.code == 0 {
			t.Errorf("malicious name %q accepted", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(h.home, ".config", "ctx", "ai", "evil")); err == nil {
		t.Error("path traversal created a directory")
	}
	if _, err := os.Stat(filepath.Join(h.work, "PWNED")); err == nil {
		t.Error("shell injection executed")
	}

	var list struct {
		Profiles []profileJSON `json:"profiles"`
	}
	r = h.mustCtx(nil, "ai", "list", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &list); err != nil {
		t.Fatalf("list --json is not clean JSON: %v\n%s", err, r.stdout)
	}
	if len(list.Profiles) != 2 || list.Profiles[0].AuthStatus != "unknown" || !list.Profiles[0].Managed {
		t.Errorf("unexpected list: %+v", list.Profiles)
	}

	for _, n := range []string{"company", "personal"} {
		r := h.mustCtx(nil, "ai", "login", "claude", n)
		if !strings.Contains(r.stderr, "Authentication successful") {
			t.Errorf("login %s: %s", n, r.stderr)
		}
		if r.stdout != "" {
			t.Errorf("login wrote to stdout: %q", r.stdout)
		}
	}
	// Logging in again is a no-op without --force.
	if r := h.mustCtx(nil, "ai", "login", "claude", "company"); !strings.Contains(r.stderr, "already authenticated") {
		t.Errorf("relogin: %s", r.stderr)
	}

	var status struct {
		Profiles []statusJSON `json:"profiles"`
	}
	r = h.mustCtx(nil, "ai", "status", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &status); err != nil {
		t.Fatalf("status --json: %v\n%s", err, r.stdout)
	}
	for _, p := range status.Profiles {
		if p.AuthStatus != "authenticated" || p.Method != "claude.ai" {
			t.Errorf("status %s = %s/%s", p.Name, p.AuthStatus, p.Method)
		}
	}
	if r := h.ctx(nil, "ai", "status", "claude", "company"); r.code != 0 {
		t.Errorf("single status exit = %d", r.code)
	}
	r = h.mustCtx(nil, "ai", "list")
	if !strings.Contains(r.stdout, "authenticated (checked") {
		t.Errorf("list should show cached status:\n%s", r.stdout)
	}

	// Logout affects only that profile.
	h.mustCtx(nil, "ai", "logout", "claude", "company")
	if r := h.ctx(nil, "ai", "status", "claude", "company"); r.code != 1 || !strings.Contains(r.stdout, "unauthenticated") {
		t.Errorf("company after logout: %+v", r)
	}
	if r := h.ctx(nil, "ai", "status", "claude", "personal"); r.code != 0 {
		t.Errorf("personal affected by company logout: %+v", r)
	}

	// Failed and cancelled logins are reported as such.
	if r := h.ctx([]string{aitest.EnvLoginExit + "=1"}, "ai", "login", "claude", "company"); r.code == 0 || strings.Contains(r.stderr, "successful") {
		t.Errorf("failed login reported success: %+v", r)
	}
	// A subscription profile that ends up with API-key auth is not "authenticated".
	if r := h.ctx([]string{aitest.EnvAuthMethod + "=api_key"}, "ai", "login", "claude", "company", "--force"); r.code == 0 || !strings.Contains(r.stderr, "mismatch") {
		t.Errorf("mismatched login reported success: %+v", r)
	}
	// Claude Code using a different directory than the profile is caught.
	if r := h.ctx([]string{aitest.EnvStatusDir + "=/elsewhere"}, "ai", "status", "claude", "personal"); r.code == 0 || !strings.Contains(r.stdout, "isolation") {
		t.Errorf("isolation failure not detected: %+v", r)
	}

	r = h.mustCtx(nil, "ai", "show", "claude", "company", "--json")
	var show profileJSON
	if err := json.Unmarshal([]byte(r.stdout), &show); err != nil {
		t.Fatalf("show --json: %v", err)
	}
	if show.ConfigDir != h.profileDir("company") || show.Description != "Company subscription" {
		t.Errorf("show = %+v", show)
	}
	h.mustCtx(nil, "ai", "show", "claude", "company")
	h.mustCtx(nil, "ai", "providers")
	h.mustCtx(nil, "ai", "providers", "--json")
	h.mustCtx(nil, "ai", "doctor")
}

func TestAIIntegration_ConcurrentRunsAreIsolated(t *testing.T) {
	h := newHarness(t)
	h.addAndLogin(t, "company", "personal")
	start := time.Now()

	extra := []string{
		aitest.EnvSleepMS + "=700",
		aitest.EnvEchoVars + "=UNRELATED",
		"UNRELATED=keep-me",
		"ANTHROPIC_BASE_URL=https://proxy.example",
		"CLAUDE_CODE_OAUTH_TOKEN=" + secretValue,
		"CLAUDE_CONFIG_DIR=/should/be/replaced",
	}
	var wg sync.WaitGroup
	results := make([]result, 2)
	for i, name := range []string{"company", "personal"} {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			results[i] = h.ctx(extra, "ai", "run", "claude", name)
		}(i, name)
	}
	wg.Wait()
	for i, r := range results {
		if r.code != 0 {
			t.Fatalf("run %d exit %d: %s", i, r.code, r.stderr)
		}
	}

	recs := h.runRecords(start)
	if len(recs) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(recs))
	}
	dirs := []string{recs[0].ConfigDir, recs[1].ConfigDir}
	slices.Sort(dirs)
	if !slices.Equal(dirs, []string{h.profileDir("company"), h.profileDir("personal")}) {
		t.Errorf("config dirs = %v", dirs)
	}
	if !recs[0].Start.Before(recs[1].End) || !recs[1].Start.Before(recs[0].End) {
		t.Error("runs did not overlap (serialised execution?)")
	}
	for _, r := range recs {
		if len(r.AuthVarsSeen) > 0 {
			t.Errorf("inherited credentials reached the profile: %v", r.AuthVarsSeen)
		}
		if r.Echo["UNRELATED"] != "keep-me" {
			t.Errorf("unrelated variable not preserved: %v", r.Echo)
		}
		if r.Cwd != h.work {
			t.Errorf("cwd = %s, want %s", r.Cwd, h.work)
		}
	}
}

func TestAIIntegration_RunProcessSemantics(t *testing.T) {
	h := newHarness(t)
	h.addAndLogin(t, "company", "personal")

	argCases := []struct {
		args []string
		want []string
	}{
		{[]string{"company", "--", "-p", "Review this repository", "--output-format", "stream-json", "--verbose"},
			[]string{"-p", "Review this repository", "--output-format", "stream-json", "--verbose"}},
		{[]string{"personal", "--continue"}, []string{"--continue"}},
		{[]string{"company", "--model", "opus"}, []string{"--model", "opus"}},
		{[]string{"company", "-p", "a -- b; $(touch PWNED)"}, []string{"-p", "a -- b; $(touch PWNED)"}},
		{[]string{"company", "--", "--", "-h"}, []string{"--", "-h"}},
		{[]string{"company"}, []string{}},
	}
	for _, c := range argCases {
		since := time.Now()
		h.mustCtx(nil, append([]string{"ai", "run", "claude"}, c.args...)...)
		recs := h.runRecords(since)
		if len(recs) != 1 {
			t.Fatalf("%v: %d records", c.args, len(recs))
		}
		if got := recs[0].Args; !slices.Equal(got, c.want) {
			t.Errorf("args %v forwarded as %q, want %q", c.args, got, c.want)
		}
	}
	if _, err := os.Stat(filepath.Join(h.work, "PWNED")); err == nil {
		t.Error("arguments were interpreted by a shell")
	}

	// Machine-readable output is untouched and the exit code is the provider's.
	payload := `{"type":"result","ok":true}` + "\n"
	r := h.ctx([]string{aitest.EnvStdout + "=" + payload, aitest.EnvExit + "=7"}, "ai", "run", "claude", "company", "--", "-p", "x", "--output-format", "json")
	if r.code != 7 || r.stdout != payload || r.stderr != "" {
		t.Errorf("run = code %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
	}

	// SIGTERM reaches the provider directly (ctx execs it: same PID).
	since := time.Now()
	cmd := exec.Command(filepath.Join(h.bin, "ctx"), "ai", "run", "claude", "company")
	cmd.Dir = h.work
	cmd.Env = h.env(aitest.EnvSleepMS + "=10000")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGTERM)
	err := cmd.Wait()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 143 {
		t.Errorf("expected exit 143 after SIGTERM, got %v", err)
	}
	recs := h.runRecords(since)
	if len(recs) != 1 || recs[0].Signal != "terminated" || recs[0].PID != cmd.Process.Pid {
		t.Errorf("signal records = %+v (ctx pid %d)", recs, cmd.Process.Pid)
	}

	// Profile resolution without a name.
	if r := h.ctx(nil, "ai", "run", "claude"); r.code == 0 || !strings.Contains(r.stderr, "company, personal") {
		t.Errorf("run without profile or default: %+v", r)
	}
	h.mustCtx(nil, "ai", "default", "claude", "personal")
	since = time.Now()
	h.mustCtx(nil, "ai", "run", "claude", "--", "-p", "x")
	if recs := h.runRecords(since); len(recs) != 1 || recs[0].ConfigDir != h.profileDir("personal") {
		t.Errorf("default not used: %+v", recs)
	}
	since = time.Now()
	h.mustCtx([]string{"CTX_AI_CLAUDE=company"}, "ai", "run", "claude")
	if recs := h.runRecords(since); len(recs) != 1 || recs[0].ConfigDir != h.profileDir("company") {
		t.Errorf("shell-active profile not preferred over default: %+v", recs)
	}
	if r := h.ctx(nil, "ai", "run", "claude", "ghost"); r.code == 0 || !strings.Contains(r.stderr, "not found") {
		t.Errorf("unknown profile: %+v", r)
	}
	// A missing binary is reported, not hidden.
	r = h.ctx([]string{"PATH=/usr/bin:/bin"}, "ai", "run", "claude", "company")
	if r.code == 0 || !strings.Contains(r.stderr, "not installed") {
		t.Errorf("missing claude: %+v", r)
	}
}

func TestAIIntegration_ExternalProfilesAndRemoval(t *testing.T) {
	h := newHarness(t)

	// An existing, unmanaged Claude configuration.
	native := filepath.Join(h.home, ".claude")
	os.MkdirAll(native, 0o700)
	os.WriteFile(filepath.Join(native, ".mock-credentials"), []byte("existing login"), 0o600)
	os.WriteFile(filepath.Join(native, "settings.json"), []byte(`{"model":"x"}`), 0o600)
	before := snapshotDir(t, native)

	if r := h.ctx(nil, "ai", "import", "claude", "legacy", "--config-dir", native); r.code == 0 {
		t.Error("import without --reference accepted")
	}
	h.mustCtx(nil, "ai", "import", "claude", "legacy", "--config-dir", "~/.claude", "--reference")
	if r := h.ctx(nil, "ai", "import", "claude", "again", "--config-dir", native, "--reference"); r.code == 0 {
		t.Error("same directory imported twice")
	}
	r := h.mustCtx(nil, "ai", "status", "claude", "legacy")
	if !strings.Contains(r.stdout, "authenticated") {
		t.Errorf("external login not visible: %s", r.stdout)
	}
	since := time.Now()
	h.mustCtx(nil, "ai", "run", "claude", "legacy", "--", "-p", "x")
	recs := h.runRecords(since)
	if len(recs) != 1 || recs[0].ConfigDirSet || recs[0].ConfigDir != native {
		t.Errorf("native default profile must run without CLAUDE_CONFIG_DIR: %+v", recs)
	}

	custom := t.TempDir()
	h.mustCtx(nil, "ai", "import", "claude", "custom", "--config-dir", custom, "--reference")
	since = time.Now()
	h.mustCtx(nil, "ai", "run", "claude", "custom")
	if recs := h.runRecords(since); len(recs) != 1 || recs[0].ConfigDir != custom || !recs[0].ConfigDirSet {
		t.Errorf("custom external dir not used: %+v", recs)
	}
	if r := h.ctx(nil, "ai", "import", "claude", "inside", "--config-dir", filepath.Join(h.home, ".config", "ctx", "ai"), "--reference"); r.code == 0 {
		t.Error("ctx's own directory imported")
	}

	// External profiles: --purge refused, removal keeps the directory.
	if r := h.ctx(nil, "ai", "remove", "claude", "legacy", "--purge", "--yes"); r.code == 0 || !strings.Contains(r.stderr, "never deletes") {
		t.Errorf("purge of external profile: %+v", r)
	}
	if r := h.ctx(nil, "ai", "logout", "claude", "legacy"); r.code == 0 {
		t.Error("logout of external profile without --yes allowed non-interactively")
	}
	if r := h.ctx(nil, "ai", "remove", "claude", "legacy"); r.code == 0 || !strings.Contains(r.stderr, "--yes") {
		t.Errorf("non-interactive remove without --yes: %+v", r)
	}
	h.mustCtx(nil, "ai", "remove", "claude", "legacy", "--yes")
	h.mustCtx(nil, "ai", "remove", "claude", "custom", "--yes", "--purge=false")
	if _, err := os.Stat(custom); err != nil {
		t.Error("external directory deleted")
	}
	if after := snapshotDir(t, native); !maps2Equal(before, after) {
		t.Errorf("existing ~/.claude was modified:\nbefore %v\nafter  %v", before, after)
	}

	// Managed profiles: plain remove keeps the directory, --purge logs out and deletes.
	h.addAndLogin(t, "company", "temp")
	h.mustCtx(nil, "ai", "remove", "claude", "temp", "--yes")
	if _, err := os.Stat(h.profileDir("temp")); err != nil {
		t.Error("remove without --purge deleted the directory")
	}
	since = time.Now()
	r = h.mustCtx(nil, "ai", "remove", "claude", "company", "--yes", "--purge")
	if _, err := os.Stat(h.profileDir("company")); !os.IsNotExist(err) {
		t.Error("purge did not delete the managed directory")
	}
	all, _ := aitest.ReadRecords(h.records)
	loggedOut := false
	for _, rec := range all {
		if !rec.Start.Before(since) && slices.Equal(rec.Args, []string{"auth", "logout"}) && rec.ConfigDir == h.profileDir("company") {
			loggedOut = true
		}
	}
	if !loggedOut {
		t.Error("purge did not log out first")
	}
	if r := h.ctx(nil, "ai", "show", "claude", "company"); r.code == 0 {
		t.Error("removed profile still registered")
	}
}

func TestAIIntegration_ContextActivation(t *testing.T) {
	h := newHarness(t)
	h.addAndLogin(t, "company")
	ctxDir := filepath.Join(h.home, ".config", "ctx", "contexts")
	os.MkdirAll(ctxDir, 0o755)
	os.WriteFile(filepath.Join(ctxDir, "dev.yaml"), []byte("name: dev\nenvironment: development\nai:\n  claude:\n    profile: company\n"), 0o644)
	os.WriteFile(filepath.Join(ctxDir, "broken.yaml"), []byte("name: broken\nenvironment: development\nai:\n  claude:\n    profile: ghost\n"), 0o644)
	os.WriteFile(filepath.Join(ctxDir, "future.yaml"), []byte("name: future\nenvironment: development\nai:\n  codex:\n    profile: x\n"), 0o644)
	os.WriteFile(filepath.Join(ctxDir, "plain.yaml"), []byte("name: plain\nenvironment: development\n"), 0o644)

	r := h.mustCtx(nil, "use", "dev")
	if !strings.Contains(r.stdout, "Claude Code: company") {
		t.Errorf("ctx use output missing AI line:\n%s", r.stdout)
	}
	env, _ := os.ReadFile(filepath.Join(h.home, ".config", "ctx", "state", "current.env"))
	if strings.Contains(string(env), "CLAUDE_CONFIG_DIR") {
		t.Error("AI variables must not be written to the shared env file")
	}
	if r := h.ctx(nil, "use", "broken"); r.code == 0 || !strings.Contains(r.stderr, "not found") {
		t.Errorf("missing profile not reported: %+v", r)
	}
	if r := h.ctx(nil, "use", "future"); r.code == 0 || !strings.Contains(r.stderr, "not implemented") {
		t.Errorf("unimplemented provider not reported: %+v", r)
	}
	if r := h.mustCtx(nil, "show", "dev"); !strings.Contains(r.stdout, "claude: company") {
		t.Errorf("show missing AI: %s", r.stdout)
	}
	if r := h.mustCtx(nil, "ai", "show", "claude", "company"); !strings.Contains(r.stdout, "Used by:       dev") {
		t.Errorf("show should list referencing contexts:\n%s", r.stdout)
	}
	// Existing commands keep working.
	h.mustCtx(nil, "list")
	h.mustCtx(nil, "use", "plain")
	h.mustCtx([]string{"CTX_CURRENT=plain"}, "deactivate")
}

func TestAIIntegration_ConcurrentRegistryWrites(t *testing.T) {
	h := newHarness(t)
	const n = 8
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = h.ctx(nil, "ai", "add", "claude", fmt.Sprintf("p%d", i), "--no-login").code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != 0 {
			t.Errorf("add p%d exited %d", i, c)
		}
	}
	var list struct {
		Profiles []profileJSON `json:"profiles"`
	}
	json.Unmarshal([]byte(h.mustCtx(nil, "ai", "list", "--json").stdout), &list)
	if len(list.Profiles) != n {
		t.Errorf("registered %d profiles, want %d", len(list.Profiles), n)
	}
	// Concurrent status checks of the same profiles.
	wg = sync.WaitGroup{}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := h.ctx(nil, "ai", "status", "--json"); r.code != 0 || !json.Valid([]byte(r.stdout)) {
				t.Errorf("concurrent status: %+v", r)
			}
		}()
	}
	wg.Wait()
}

func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if info.IsDir() {
			out[rel] = "dir"
			return nil
		}
		data, _ := os.ReadFile(path)
		out[rel] = fmt.Sprintf("%o:%s", info.Mode().Perm(), data)
		return nil
	})
	return out
}

func maps2Equal(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestAIIntegration_AccountIdentity(t *testing.T) {
	h := newHarness(t)
	h.mustCtx(nil, "ai", "add", "claude", "company", "--no-login", "--email", "company@example.com")
	h.mustCtx(nil, "ai", "add", "claude", "personal", "--no-login", "--email", "me@example.com")

	// The mock signs in as <profile>@example.com.
	r := h.mustCtx(nil, "ai", "login", "claude", "company")
	if !strings.Contains(r.stderr, "Authentication successful (claude/company, company@example.com (Mock Org))") || strings.Contains(r.stderr, "expects") {
		t.Errorf("login identity:\n%s", r.stderr)
	}
	r = h.mustCtx(nil, "ai", "login", "claude", "personal")
	if !strings.Contains(r.stderr, "Signed in as personal@example.com, but claude/personal expects me@example.com") {
		t.Errorf("wrong-account warning missing:\n%s", r.stderr)
	}

	var status struct {
		Profiles []statusJSON `json:"profiles"`
	}
	r = h.mustCtx(nil, "ai", "status", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &status); err != nil {
		t.Fatal(err)
	}
	for _, p := range status.Profiles {
		if p.Email != p.Name+"@example.com" || p.OrgName != "Mock Org" || p.SubscriptionType != "max" {
			t.Errorf("status identity for %s = %+v", p.Name, p)
		}
	}
	r = h.mustCtx(nil, "ai", "status")
	if !strings.Contains(r.stdout, "ACCOUNT") || !strings.Contains(r.stdout, "company@example.com") {
		t.Errorf("status table:\n%s", r.stdout)
	}
	r = h.mustCtx(nil, "ai", "show", "claude", "company")
	if !strings.Contains(r.stdout, "Account:       company@example.com (Mock Org), max") {
		t.Errorf("show:\n%s", r.stdout)
	}

	// After logout no identity is reported.
	h.mustCtx(nil, "ai", "logout", "claude", "company")
	r = h.ctx(nil, "ai", "status", "claude", "company", "--json")
	if strings.Contains(r.stdout, "company@example.com") {
		t.Errorf("identity reported after logout:\n%s", r.stdout)
	}
}

func TestAIIntegration_MissingProfileArgs(t *testing.T) {
	h := newHarness(t)
	r := h.ctx(nil, "ai", "add", "--no-login")
	if r.code == 0 || !strings.Contains(r.stderr, "profile name is required") {
		t.Errorf("bare add (non-interactive): %+v", r)
	}
	h.mustCtx(nil, "ai", "add", "claude", "company", "--no-login")
	for _, args := range [][]string{{"ai", "show"}, {"ai", "login"}, {"ai", "logout", "claude"}, {"ai", "remove"}} {
		r := h.ctx(nil, args...)
		if r.code == 0 || !strings.Contains(r.stderr, "name the profile: ctx ai "+args[1]+" <provider> <name>") || !strings.Contains(r.stderr, "claude company") {
			t.Errorf("%v: %+v", args, r)
		}
	}
}
