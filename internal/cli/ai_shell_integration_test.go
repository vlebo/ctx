// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vlebo/ctx/internal/ai/aitest"
)

// shellScript exercises the shell hook end to end. Each "show" line prints
// the variables under test; "<unset>" distinguishes unset from empty.
const shellScript = `
show() { printf '%s|CCD=%s|KEY=%s|URL=%s|MARK=%s/%s|OTHER=%s\n' "$1" "${CLAUDE_CONFIG_DIR-<unset>}" "${ANTHROPIC_API_KEY-<unset>}" "${ANTHROPIC_BASE_URL-<unset>}" "${CTX_AI_CLAUDE-<unset>}" "${CTX_AI_CLAUDE_SOURCE-<unset>}" "${OTHER-<unset>}"; }
export ANTHROPIC_API_KEY="orig 'quoted' \$x"
export ANTHROPIC_BASE_URL=""
export OTHER=untouched
unset CLAUDE_CONFIG_DIR
eval "$(ctx shell-hook --shell $SHELL_NAME)"
show start
ctx ai use claude company
show use-company
if env | grep -q __CTX_AI_STATE; then echo LEAK-exported-state; fi
if env | grep -q "^ANTHROPIC_API_KEY="; then echo LEAK-api-key; fi
ctx ai use claude personal
show use-personal
$SHELL_NAME -c 'printf "sub|CCD=%s|MARK=%s\n" "${CLAUDE_CONFIG_DIR-<unset>}" "${CTX_AI_CLAUDE-<unset>}"'
ctx ai deactivate claude
show deactivated
ctx ai run claude company -- -p hello
show after-run
claude-company --print "a b"
show after-shortcut
ctx use dev
show ctx-dev
ctx use stage
show ctx-stage
ctx ai use claude company
show shell-over-ctx
ctx ai deactivate claude
show back-to-ctx
ctx deactivate
show ctx-deactivated
ctx ai use claude temp
ctx ai remove claude temp --yes
show removed-active
ctx ai deactivate claude
show nothing-active
ctx use proxy
show ctx-proxy
ctx deactivate
show proxy-deactivated
`

func TestAIShellIntegration(t *testing.T) {
	for _, sh := range []string{"bash", "zsh"} {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			h := newHarness(t)
			h.addAndLogin(t, "company", "personal", "temp")
			ctxDir := filepath.Join(h.home, ".config", "ctx", "contexts")
			os.MkdirAll(ctxDir, 0o755)
			os.WriteFile(filepath.Join(ctxDir, "dev.yaml"), []byte("name: dev\nenvironment: development\nai:\n  claude:\n    profile: company\n"), 0o644)
			os.WriteFile(filepath.Join(ctxDir, "stage.yaml"), []byte("name: stage\nenvironment: development\nai:\n  claude:\n    profile: personal\n"), 0o644)
			// The context's own value hidden by the profile must not come back on deactivate.
			os.WriteFile(filepath.Join(ctxDir, "proxy.yaml"), []byte("name: proxy\nenvironment: development\nenv:\n  ANTHROPIC_BASE_URL: https://proxy.example\nai:\n  claude:\n    profile: company\n"), 0o644)

			args := []string{"-c", shellScript}
			if sh == "zsh" {
				args = []string{"-f", "-c", shellScript}
			}
			since := time.Now()
			cmd := exec.Command(bin, args...)
			cmd.Dir = h.work
			env := h.env("SHELL_NAME="+sh, aitest.EnvEchoVars+"=CTX_AI_CLAUDE,CTX_AI_CLAUDE_SOURCE")
			// The script sets its own ANTHROPIC_API_KEY.
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			got := map[string]string{}
			for _, line := range strings.Split(string(out), "\n") {
				if i := strings.Index(line, "|"); i > 0 {
					got[line[:i]] = line[i+1:]
				}
				if strings.HasPrefix(line, "LEAK") {
					t.Errorf("%s", line)
				}
			}
			company, personal := h.profileDir("company"), h.profileDir("personal")
			orig := "CCD=<unset>|KEY=orig 'quoted' $x|URL=|MARK=<unset>/<unset>|OTHER=untouched"
			want := map[string]string{
				"start":           orig,
				"use-company":     "CCD=" + company + "|KEY=<unset>|URL=<unset>|MARK=company/shell|OTHER=untouched",
				"use-personal":    "CCD=" + personal + "|KEY=<unset>|URL=<unset>|MARK=personal/shell|OTHER=untouched",
				"sub":             "CCD=" + personal + "|MARK=personal",
				"deactivated":     orig,
				"after-run":       orig,
				"after-shortcut":  orig,
				"ctx-dev":         "CCD=" + company + "|KEY=<unset>|URL=<unset>|MARK=company/context|OTHER=untouched",
				"ctx-stage":       "CCD=" + personal + "|KEY=<unset>|URL=<unset>|MARK=personal/context|OTHER=untouched",
				"shell-over-ctx":  "CCD=" + company + "|KEY=<unset>|URL=<unset>|MARK=company/shell|OTHER=untouched",
				"back-to-ctx":     "CCD=" + personal + "|KEY=<unset>|URL=<unset>|MARK=personal/context|OTHER=untouched",
				"ctx-deactivated": orig,
				"ctx-proxy":       "CCD=" + company + "|KEY=<unset>|URL=<unset>|MARK=company/context|OTHER=untouched",
				// ctx deactivate unsets context variables (it does not restore them).
				"proxy-deactivated": "CCD=<unset>|KEY=orig 'quoted' $x|URL=<unset>|MARK=<unset>/<unset>|OTHER=untouched",
				"removed-active":    orig,
				"nothing-active":    orig,
			}
			for step, w := range want {
				if got[step] != w {
					t.Errorf("%s:\n got  %s\n want %s", step, got[step], w)
				}
			}
			if !strings.Contains(string(out), "keeping shell profile 'company'") {
				t.Errorf("missing precedence notice:\n%s", out)
			}

			recs := h.runRecords(since)
			if len(recs) != 2 {
				t.Fatalf("expected 2 assistant runs, got %d", len(recs))
			}
			for _, r := range recs {
				if r.ConfigDir != company || len(r.AuthVarsSeen) > 0 || r.Echo["CTX_AI_CLAUDE"] != "company" || r.Echo["CTX_AI_CLAUDE_SOURCE"] != "shell" {
					t.Errorf("run record = %+v", r)
				}
			}
			if strings.Join(recs[1].Args, ",") != "--print,a b" {
				t.Errorf("shortcut args = %q", recs[1].Args)
			}
		})
	}
}

// TestAIShellIntegration_DefaultProfile checks that an opted-in default is
// applied only in shells without their own Claude configuration.
func TestAIShellIntegration_DefaultProfile(t *testing.T) {
	bin, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	h := newHarness(t)
	h.addAndLogin(t, "personal")
	h.mustCtx(nil, "ai", "default", "claude", "personal", "--activate-in-shell")

	run := func(prelude string) string {
		script := prelude + `
eval "$(ctx shell-hook --shell bash)"
printf '%s/%s' "${CLAUDE_CONFIG_DIR-<unset>}" "${CTX_AI_CLAUDE_SOURCE-<unset>}"`
		cmd := exec.Command(bin, "-c", script)
		cmd.Env = h.env()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	// h.env() sets ANTHROPIC_API_KEY, i.e. the user has their own setup.
	if got := run(""); got != "<unset>/<unset>" {
		t.Errorf("default overrode an existing API key setup: %s", got)
	}
	if got := run("unset ANTHROPIC_API_KEY"); got != h.profileDir("personal")+"/default" {
		t.Errorf("default not applied in a clean shell: %s", got)
	}
	if got := run("unset ANTHROPIC_API_KEY; export CLAUDE_CONFIG_DIR=/mine"); got != "/mine/<unset>" {
		t.Errorf("default overrode an existing CLAUDE_CONFIG_DIR: %s", got)
	}
}
