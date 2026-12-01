// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"slices"
	"strings"
	"testing"
)

// fakeShell applies ops to a map, standing in for a real shell.
type fakeShell struct {
	vars  map[string]string
	state string
}

func newFakeShell(initial map[string]string) *fakeShell {
	v := map[string]string{}
	for k, val := range initial {
		v[k] = val
	}
	return &fakeShell{vars: v}
}

func (f *fakeShell) getenv(name string) (string, bool) {
	v, ok := f.vars[name]
	return v, ok
}

func (f *fakeShell) apply(t *testing.T, ops []Op) {
	t.Helper()
	for _, op := range ops {
		if op.Local {
			if op.Name != ShellStateVar {
				t.Fatalf("unexpected local var %s", op.Name)
			}
			if op.Unset {
				f.state = ""
			} else {
				f.state = op.Value
			}
			continue
		}
		if op.Unset {
			delete(f.vars, op.Name)
		} else {
			f.vars[op.Name] = op.Value
		}
	}
}

// step runs one transition against the fake shell.
func (f *fakeShell) step(t *testing.T, desired map[string]Desired) {
	t.Helper()
	st, err := DecodeShellState(f.state)
	if err != nil {
		t.Fatal(err)
	}
	_, ops, err := Transition(st, f.getenv, desired)
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, ops)
}

func claudePatch(dir string) EnvironmentPatch {
	return EnvironmentPatch{
		Set:   map[string]string{"CLAUDE_CONFIG_DIR": dir},
		Unset: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN"},
	}
}

func want(t *testing.T, f *fakeShell, name string, value string, set bool) {
	t.Helper()
	got, ok := f.vars[name]
	if ok != set || got != value {
		t.Errorf("%s = %q (set=%v), want %q (set=%v)", name, got, ok, value, set)
	}
}

func TestTransition_RestoresSetEmptyAndUnset(t *testing.T) {
	f := newFakeShell(map[string]string{
		"ANTHROPIC_API_KEY":  "secret-original",
		"ANTHROPIC_BASE_URL": "", // set but empty
		"UNRELATED":          "keep",
	})
	f.step(t, map[string]Desired{"claude": {Patch: claudePatch("/p/company"), Profile: "company", Source: SourceShell}})

	want(t, f, "CLAUDE_CONFIG_DIR", "/p/company", true)
	want(t, f, "ANTHROPIC_API_KEY", "", false)
	want(t, f, "ANTHROPIC_BASE_URL", "", false)
	want(t, f, "CTX_AI_CLAUDE", "company", true)
	want(t, f, "CTX_AI_CLAUDE_SOURCE", "shell", true)
	want(t, f, "UNRELATED", "keep", true)
	if f.state == "" {
		t.Fatal("state not stored")
	}

	// Switch profile: originals must still be the pre-ctx values.
	f.step(t, map[string]Desired{"claude": {Patch: claudePatch("/p/personal"), Profile: "personal", Source: SourceContext}})
	want(t, f, "CLAUDE_CONFIG_DIR", "/p/personal", true)
	want(t, f, "CTX_AI_CLAUDE_SOURCE", "context", true)

	// Deactivate everything.
	f.step(t, nil)
	want(t, f, "ANTHROPIC_API_KEY", "secret-original", true)
	want(t, f, "ANTHROPIC_BASE_URL", "", true)
	want(t, f, "CLAUDE_CONFIG_DIR", "", false)
	want(t, f, "CTX_AI_CLAUDE", "", false)
	want(t, f, "CTX_AI_CLAUDE_SOURCE", "", false)
	want(t, f, "UNRELATED", "keep", true)
	if f.state != "" {
		t.Error("state should be cleared when nothing is active")
	}
}

func TestTransition_RestoresOriginalConfigDir(t *testing.T) {
	f := newFakeShell(map[string]string{"CLAUDE_CONFIG_DIR": "/home/u/.claude-own"})
	f.step(t, map[string]Desired{"claude": {Patch: claudePatch("/p/company"), Profile: "company", Source: SourceShell}})
	want(t, f, "CLAUDE_CONFIG_DIR", "/p/company", true)
	f.step(t, map[string]Desired{})
	want(t, f, "CLAUDE_CONFIG_DIR", "/home/u/.claude-own", true)
}

func TestTransition_NoopWhenNothingActive(t *testing.T) {
	_, ops, err := Transition(NewShellState(), func(string) (string, bool) { return "", false }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 0 {
		t.Errorf("expected no ops, got %+v", ops)
	}
}

func TestTransition_ProviderConflict(t *testing.T) {
	p := EnvironmentPatch{Set: map[string]string{"X": "1"}}
	_, _, err := Transition(NewShellState(), func(string) (string, bool) { return "", false }, map[string]Desired{
		"a": {Patch: p, Profile: "x"}, "b": {Patch: p, Profile: "y"},
	})
	if err == nil {
		t.Error("expected conflict error")
	}
}

func TestShellState_EncodeDecode(t *testing.T) {
	st := NewShellState()
	if st.Encode() != "" {
		t.Error("empty state should encode to empty string")
	}
	st.Saved["ANTHROPIC_API_KEY"] = SavedVar{Value: "v", Set: true}
	st.Shell["claude"] = "company"
	st.Applied["claude"] = Applied{Profile: "company", Source: SourceShell, Vars: []string{"ANTHROPIC_API_KEY"}}
	enc := st.Encode()
	if strings.Contains(enc, "ANTHROPIC") {
		t.Error("encoding should be opaque")
	}
	got, err := DecodeShellState(enc)
	if err != nil {
		t.Fatal(err)
	}
	if got.Shell["claude"] != "company" || got.Saved["ANTHROPIC_API_KEY"].Value != "v" {
		t.Errorf("round trip mismatch: %+v", got)
	}

	for _, bad := range []string{"%%%", "bm90IGpzb24=", "eyJzYXZlZCI6eyJBO0IiOnsicyI6dHJ1ZX19fQ=="} {
		if _, err := DecodeShellState(bad); err == nil {
			t.Errorf("DecodeShellState(%q) accepted", bad)
		}
	}
}

func TestReconstruct_SubShell(t *testing.T) {
	env := map[string]string{
		"CTX_AI_CLAUDE":        "company",
		"CTX_AI_CLAUDE_SOURCE": "shell",
		"CLAUDE_CONFIG_DIR":    "/p/company",
	}
	getenv := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	st := Reconstruct(getenv, []string{"claude"}, func(provider, profile string) (EnvironmentPatch, error) {
		return claudePatch("/p/" + profile), nil
	})
	if st.Shell["claude"] != "company" || st.Applied["claude"].Source != SourceShell {
		t.Fatalf("reconstruct = %+v", st)
	}
	if !slices.Contains(st.LostOriginals(), "CLAUDE_CONFIG_DIR") {
		t.Error("originals should be marked unknown")
	}

	f := newFakeShell(env)
	f.state = st.Encode()
	f.step(t, nil)
	want(t, f, "CLAUDE_CONFIG_DIR", "", false)
	want(t, f, "CTX_AI_CLAUDE", "", false)
}

func TestEnvironmentPatch_Apply(t *testing.T) {
	environ := []string{"A=1", "B=2", "ANTHROPIC_API_KEY=secret", "PATH=/bin", "WEIRD"}
	orig := slices.Clone(environ)
	p := EnvironmentPatch{Set: map[string]string{"C": "3", "A": "override"}, Unset: []string{"ANTHROPIC_API_KEY", "MISSING"}}
	out := p.Apply(environ)
	if !slices.Equal(environ, orig) {
		t.Error("Apply mutated its input")
	}
	for _, w := range []string{"A=override", "B=2", "C=3", "PATH=/bin", "WEIRD"} {
		if !slices.Contains(out, w) {
			t.Errorf("missing %s in %v", w, out)
		}
	}
	for _, kv := range out {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") || kv == "A=1" {
			t.Errorf("unexpected %s", kv)
		}
	}
	if v, ok := LookupEnv(out, "A"); !ok || v != "override" {
		t.Errorf("LookupEnv(A) = %q, %v", v, ok)
	}
	if got := p.Vars(); !slices.Equal(got, []string{"A", "ANTHROPIC_API_KEY", "C", "MISSING"}) {
		t.Errorf("Vars() = %v", got)
	}
	w := p.With("MISSING", "now")
	if w.Set["MISSING"] != "now" || slices.Contains(w.Unset, "MISSING") || p.Set["MISSING"] != "" {
		t.Errorf("With() = %+v (original %+v)", w, p)
	}
}

func TestMarkerNames(t *testing.T) {
	if MarkerName("claude") != "CTX_AI_CLAUDE" || SourceMarkerName("my-tool") != "CTX_AI_MY_TOOL_SOURCE" {
		t.Error("unexpected marker names")
	}
}
