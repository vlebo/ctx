// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"strings"
	"testing"
)

// maliciousNames covers path traversal, shell metacharacters and other
// values that must never become a profile or shortcut name.
var maliciousNames = []string{
	"", ".", "..", "../evil", "a/b", `a\b`, "/abs", ".hidden", "-flag", "_x",
	"a b", "a;rm -rf ~", "$(id)", "`id`", "a|b", "a&b", "a>b", "a'b", `a"b`,
	"a\nb", "a\x00b", "ünïcode", "a*", "a?", "~", "a=b", "a$b", "a{b}",
	strings.Repeat("a", 64),
}

func TestValidateName(t *testing.T) {
	for _, good := range []string{"company", "personal", "a", "A1", "my-work_2", strings.Repeat("a", 63)} {
		if err := ValidateName(good); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", good, err)
		}
	}
	for _, bad := range maliciousNames {
		if err := ValidateName(bad); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", bad)
		}
	}
	for _, reserved := range []string{"default", "none", "all", "Default"} {
		if err := ValidateName(reserved); err == nil {
			t.Errorf("ValidateName(%q) = nil, want reserved error", reserved)
		}
	}
}

func TestValidateShortcut(t *testing.T) {
	if err := ValidateShortcut("claude-company"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := ValidateShortcut("ctx"); err == nil {
		t.Error("ctx must be reserved")
	}
	for _, bad := range maliciousNames {
		if err := ValidateShortcut(bad); err == nil {
			t.Errorf("ValidateShortcut(%q) = nil, want error", bad)
		}
	}
}

func TestShortcutName(t *testing.T) {
	tests := []struct{ pattern, want string }{
		{"", "claude-company"},
		{"{provider}-{profile}", "claude-company"},
		{"ai-{profile}", "ai-company"},
		{"{profile}", "company"},
	}
	for _, tt := range tests {
		if got := ShortcutName(tt.pattern, "claude", "company"); got != tt.want {
			t.Errorf("ShortcutName(%q) = %q, want %q", tt.pattern, got, tt.want)
		}
	}
}

func TestValidEnvName(t *testing.T) {
	for _, good := range []string{"A", "_A", "CLAUDE_CONFIG_DIR", "a1"} {
		if !ValidEnvName(good) {
			t.Errorf("ValidEnvName(%q) = false", good)
		}
	}
	for _, bad := range []string{"", "1A", "A-B", "A B", "A;B", "$(x)", "A=B"} {
		if ValidEnvName(bad) {
			t.Errorf("ValidEnvName(%q) = true", bad)
		}
	}
}
