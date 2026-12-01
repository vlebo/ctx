// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeContext(t *testing.T, mgr *Manager, name, content string) {
	t.Helper()
	if err := os.MkdirAll(mgr.ContextsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mgr.ContextsDir(), name+".yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAIContext_Inheritance(t *testing.T) {
	mgr := NewManagerWithDir(t.TempDir())
	writeContext(t, mgr, "base", `name: base
abstract: true
environment: development
ai:
  claude:
    profile: company
  codex:
    profile: personal
`)
	writeContext(t, mgr, "dev", `name: dev
extends: base
`)
	writeContext(t, mgr, "override", `name: override
extends: base
ai:
  claude:
    profile: consulting
`)
	writeContext(t, mgr, "optout", `name: optout
extends: base
ai:
  claude:
    disabled: true
`)
	writeContext(t, mgr, "reenable", `name: reenable
extends: optout
ai:
  claude:
    profile: work
`)
	writeContext(t, mgr, "templated", `name: templated
extends: base
env:
  AI_PROFILE: templated-acct
ai:
  claude:
    profile: ${AI_PROFILE}
`)

	tests := map[string]map[string]string{
		"dev":       {"claude": "company", "codex": "personal"},
		"override":  {"claude": "consulting", "codex": "personal"},
		"optout":    {"codex": "personal"},
		"reenable":  {"claude": "work", "codex": "personal"},
		"templated": {"claude": "templated-acct", "codex": "personal"},
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := mgr.LoadContext(name)
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.ActiveAI()
			if len(got) != len(want) {
				t.Fatalf("ActiveAI() = %v, want %v", got, want)
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("ActiveAI()[%s] = %q, want %q", k, got[k], v)
				}
			}
		})
	}

	// Loading a child must not mutate the parent's shared entries.
	base, _ := mgr.LoadContext("base")
	if base.ActiveAI()["claude"] != "company" {
		t.Errorf("parent changed: %v", base.ActiveAI())
	}
}

func TestAIContext_Validation(t *testing.T) {
	tests := []struct {
		name    string
		ai      map[string]*AIProviderRef
		wantErr string
	}{
		{"valid", map[string]*AIProviderRef{"claude": {Profile: "company"}}, ""},
		{"disabled", map[string]*AIProviderRef{"claude": {Disabled: true}}, ""},
		{"nil entry", map[string]*AIProviderRef{"claude": nil}, ""},
		{"missing profile", map[string]*AIProviderRef{"claude": {}}, "profile is required"},
		{"traversal", map[string]*AIProviderRef{"claude": {Profile: "../x"}}, "invalid profile name"},
		{"injection", map[string]*AIProviderRef{"claude": {Profile: "a;rm -rf ~"}}, "invalid profile name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateContext(&ContextConfig{Name: "x", AI: tt.ai})
			if tt.wantErr == "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestAIContext_DisplayAndCompatibility(t *testing.T) {
	cfg := &ContextConfig{Name: "x", AI: map[string]*AIProviderRef{"claude": {Profile: "company"}, "codex": {Disabled: true}}}
	if !slices.Contains(cfg.GetExtras(), "ai") {
		t.Error("GetExtras() should include ai")
	}
	details := FormatContextDetails(cfg)
	if !strings.Contains(details, "AI:\n  claude: company\n  codex: disabled") {
		t.Errorf("details missing AI section:\n%s", details)
	}
	if slices.Contains((&ContextConfig{Name: "y"}).GetExtras(), "ai") {
		t.Error("contexts without ai: must not list it")
	}

	// AI variables never go into the shared env file.
	mgr := NewManagerWithDir(t.TempDir())
	for k := range mgr.GenerateEnvVars(cfg) {
		if strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "ANTHROPIC") || strings.HasPrefix(k, "CTX_AI") {
			t.Errorf("GenerateEnvVars must not emit %s", k)
		}
	}
}
