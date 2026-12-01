// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vlebo/ctx/internal/ai"
)

// hostileValues must round-trip through the generated shell code unchanged
// and must never execute anything.
var hostileValues = []string{
	"plain",
	"",
	"with space",
	"single ' quote",
	`double " quote`,
	"$(touch PWNED)",
	"`touch PWNED`",
	"${HOME}",
	"$HOME",
	`back\slash \' \\`,
	"semi; touch PWNED",
	"new\nline",
	"tab\there",
	"glob * ? [a]",
	"!history",
	"#comment",
	"'; touch PWNED; echo '",
	"ünïcode ✓",
}

func requireShell(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not installed", name)
	}
	return path
}

func TestRenderOps_RoundTripInRealShells(t *testing.T) {
	for _, sh := range []ShellType{ShellBash, ShellZsh, ShellFish} {
		t.Run(string(sh), func(t *testing.T) {
			bin := requireShell(t, string(sh))
			dir := t.TempDir()
			for i, v := range hostileValues {
				ops := []ai.Op{{Name: "CTX_TEST_V", Value: v}, {Name: "CTX_TEST_L", Value: v, Local: true}}
				code, err := RenderOps(sh, ops)
				if err != nil {
					t.Fatal(err)
				}
				var script string
				if sh == ShellFish {
					script = code + "printf '%s' \"$CTX_TEST_V\" > out_v; printf '%s' \"$CTX_TEST_L\" > out_l\n" +
						"if set -qx CTX_TEST_L; echo exported > out_x; end\n"
				} else {
					script = code + "printf '%s' \"$CTX_TEST_V\" > out_v; printf '%s' \"$CTX_TEST_L\" > out_l\n" +
						"if env | grep -q '^CTX_TEST_L='; then echo exported > out_x; fi\n"
				}
				cmd := exec.Command(bin, "-c", script)
				cmd.Dir = dir
				if sh == ShellZsh {
					cmd = exec.Command(bin, "-f", "-c", script)
					cmd.Dir = dir
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("value %d: %v\n%s", i, err, out)
				}
				for _, f := range []string{"out_v", "out_l"} {
					got, _ := os.ReadFile(filepath.Join(dir, f))
					if string(got) != v {
						t.Errorf("value %d (%s): got %q, want %q", i, f, got, v)
					}
				}
				if _, err := os.Stat(filepath.Join(dir, "out_x")); err == nil {
					t.Error("local variable was exported")
					os.Remove(filepath.Join(dir, "out_x"))
				}
				if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
					t.Fatalf("value %d executed code", i)
				}
			}

			// Unset removes the variable.
			code, _ := RenderOps(sh, []ai.Op{{Name: "CTX_TEST_V", Unset: true}})
			check := "if [ -z \"${CTX_TEST_V+x}\" ]; then echo gone; fi"
			if sh == ShellFish {
				check = "if not set -q CTX_TEST_V; echo gone; end"
			}
			cmd := exec.Command(bin, "-c", code+check)
			cmd.Env = append(os.Environ(), "CTX_TEST_V=present")
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "gone" {
				t.Errorf("unset failed: %v %q", err, out)
			}
		})
	}
}

func TestRenderOps_RejectsInvalidNames(t *testing.T) {
	for _, sh := range []ShellType{ShellBash, ShellZsh, ShellFish} {
		for _, bad := range []string{"", "A B", "A;rm", "$(x)", "1A"} {
			if _, err := RenderOps(sh, []ai.Op{{Name: bad, Value: "x"}}); err == nil {
				t.Errorf("%s accepted name %q", sh, bad)
			}
		}
	}
	if _, err := RenderOps("tcsh", []ai.Op{{Name: "A", Value: "x"}}); err == nil {
		t.Error("unsupported shell accepted")
	}
}

func TestRenderOps_Fish(t *testing.T) {
	code, err := RenderOps(ShellFish, []ai.Op{
		{Name: "A", Value: `it's \ here`},
		{Name: "B", Unset: true},
		{Name: "C", Value: "local", Local: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "set -gx A 'it\\'s \\\\ here'\nset -q B; and set -e -g B\nset -qU B; and set -gu B ''\nset -g C 'local'\n"
	if code != want {
		t.Errorf("fish code =\n%s\nwant\n%s", code, want)
	}
}

func TestRenderShortcuts_Validation(t *testing.T) {
	bad := [][]Shortcut{
		{{Name: "a;rm", Provider: "claude", Profile: "x"}},
		{{Name: "ok", Provider: "claude", Profile: "$(id)"}},
		{{Name: "ok", Provider: "cl aude", Profile: "x"}},
		{{Name: "ctx", Provider: "claude", Profile: "x"}},
	}
	for _, list := range bad {
		if _, err := RenderShortcuts(ShellBash, list); err == nil {
			t.Errorf("accepted %+v", list)
		}
	}
}

// TestRenderShortcuts_InRealShells defines shortcuts, runs one with tricky
// arguments through a fake ctx, refreshes, and checks that existing commands
// are never shadowed.
func TestRenderShortcuts_InRealShells(t *testing.T) {
	for _, sh := range []ShellType{ShellBash, ShellZsh} {
		t.Run(string(sh), func(t *testing.T) {
			bin := requireShell(t, string(sh))
			dir := t.TempDir()
			fakeCtx := filepath.Join(dir, "ctx")
			os.WriteFile(fakeCtx, []byte("#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done\n"), 0o755)

			first, _ := RenderShortcuts(sh, []Shortcut{
				{Name: "claude-company", Provider: "claude", Profile: "company"},
				{Name: "ls", Provider: "claude", Profile: "personal"}, // collides with a real command
			})
			second, _ := RenderShortcuts(sh, []Shortcut{{Name: "claude-personal", Provider: "claude", Profile: "personal"}})
			script := first +
				"claude-company -p 'a b' \"\\$(x)\" --flag\necho\n" +
				"type ls | head -1\n" +
				second +
				"if type claude-company >/dev/null 2>&1; then echo stale; else echo removed; fi\n" +
				"claude-personal\necho\n"
			args := []string{"-c", script}
			if sh == ShellZsh {
				args = []string{"-f", "-c", script}
			}
			cmd := exec.Command(bin, args...)
			cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			s := string(out)
			if !strings.Contains(s, "[ai][run][claude][company][--][-p][a b][$(x)][--flag]") {
				t.Errorf("arguments not forwarded verbatim:\n%s", s)
			}
			if !strings.Contains(s, "shortcut 'ls' not defined") || strings.Contains(s, "ls is a function") || strings.Contains(s, "ls is a shell function") {
				t.Errorf("existing command was shadowed or not reported:\n%s", s)
			}
			if !strings.Contains(s, "removed") {
				t.Errorf("stale shortcut survived refresh:\n%s", s)
			}
			if !strings.Contains(s, "[ai][run][claude][personal][--]") {
				t.Errorf("refreshed shortcut missing:\n%s", s)
			}
		})
	}
}

func TestRenderShortcuts_Fish(t *testing.T) {
	code, err := RenderShortcuts(ShellFish, []Shortcut{{Name: "claude-company", Provider: "claude", Profile: "company"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"for __ctx_n in $__ctx_ai_shortcuts; functions -e $__ctx_n; end",
		"if not type -q claude-company",
		"command ctx ai run claude company -- $argv",
		"set -g -a __ctx_ai_shortcuts claude-company",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("fish shortcuts missing %q:\n%s", want, code)
		}
	}
}

func TestGenerateHook_AIIntegration(t *testing.T) {
	cfg := HookConfig{ConfigDir: "/c", StateDir: "/c/state", PromptFormat: "[ctx: {{.Name}}]"}
	for _, sh := range []ShellType{ShellBash, ShellZsh, ShellFish} {
		hook, err := GenerateHook(sh, cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"__ctx_eval ai sync --shell " + string(sh),
			"__ctx_eval ai sync --shortcuts --shell " + string(sh),
			"--export --shell " + string(sh),
			"__CTX_AI_STATE",
		} {
			if !strings.Contains(hook, want) {
				t.Errorf("%s hook missing %q", sh, want)
			}
		}
		if strings.Contains(hook, "export __ctx_ai_state") || strings.Contains(hook, "set -gx __ctx_ai_state") {
			t.Errorf("%s hook exports the AI state", sh)
		}
	}
}

func TestGenerateHook_SyntaxCheck(t *testing.T) {
	cfg := HookConfig{ConfigDir: "/c", StateDir: "/c/state", PromptFormat: "[ctx: {{.Name}}{{if .IsProd}} !{{end}}]"}
	for _, sh := range []ShellType{ShellBash, ShellZsh, ShellFish} {
		t.Run(string(sh), func(t *testing.T) {
			bin := requireShell(t, string(sh))
			hook, err := GenerateHook(sh, cfg)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-n", "-c", hook}
			if sh == ShellFish {
				args = []string{"--no-execute", "-c", hook}
			}
			if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
				t.Errorf("syntax error: %v\n%s", err, out)
			}
		})
	}
}
