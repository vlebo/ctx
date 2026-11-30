// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/vlebo/ctx/internal/ai"
	"github.com/vlebo/ctx/internal/config"
)

func newTestAIEnv(t *testing.T, names ...string) *aiEnv {
	t.Helper()
	mgr := config.NewManagerWithDir(t.TempDir())
	env := &aiEnv{mgr: mgr, store: ai.NewStore(mgr.ConfigDir())}
	for _, n := range names {
		err := env.store.Update(func(r *ai.Registry) error {
			return r.Add(&ai.Profile{Provider: "claude", Name: n, AuthMethod: ai.AuthSubscription})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return env
}

func stubPrompt(t *testing.T, interactive bool, input string) {
	t.Helper()
	oldI, oldIn, oldOut := isInteractive, promptIn, promptOut
	isInteractive = func() bool { return interactive }
	promptIn, promptOut = strings.NewReader(input), io.Discard
	t.Cleanup(func() { isInteractive, promptIn, promptOut = oldI, oldIn, oldOut })
}

func TestPickProfile(t *testing.T) {
	env := newTestAIEnv(t, "company", "personal")

	// Both arguments: no prompt at all.
	stubPrompt(t, false, "")
	if _, _, p, err := env.pickProfile([]string{"claude", "personal"}, "show"); err != nil || p.Name != "personal" {
		t.Fatalf("explicit = %v, %v", p, err)
	}

	// Non-interactive: never prompts, says what to pass.
	for _, args := range [][]string{nil, {"claude"}} {
		_, _, _, err := env.pickProfile(args, "login")
		if err == nil || !strings.Contains(err.Error(), "ctx ai login <provider> <name>") || !strings.Contains(err.Error(), "claude company, claude personal") {
			t.Errorf("args %v: err = %v", args, err)
		}
	}
	if _, _, _, err := env.pickProfile([]string{"codex"}, "show"); err == nil {
		t.Error("unimplemented provider accepted")
	}

	// Interactive: choose from the list.
	stubPrompt(t, true, "2\n")
	if _, _, p, err := env.pickProfile(nil, "show"); err != nil || p.Name != "personal" {
		t.Errorf("interactive choice = %v, %v", p, err)
	}

	// Interactive with a single profile: used directly.
	single := newTestAIEnv(t, "only")
	stubPrompt(t, true, "")
	if _, _, p, err := single.pickProfile([]string{"claude"}, "login"); err != nil || p.Name != "only" {
		t.Errorf("single = %v, %v", p, err)
	}

	empty := newTestAIEnv(t)
	if _, _, _, err := empty.pickProfile(nil, "show"); err == nil || !strings.Contains(err.Error(), "ctx ai add") {
		t.Errorf("empty registry err = %v", err)
	}
}
