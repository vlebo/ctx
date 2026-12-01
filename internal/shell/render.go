// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package shell

import (
	"fmt"
	"strings"

	"github.com/vlebo/ctx/internal/ai"
)

// QuotePOSIX quotes s for bash and zsh: the value is wrapped in single
// quotes and each embedded single quote closes the quoting, adds an escaped
// quote and reopens it. Nothing inside is expanded by the shell.
func QuotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// QuoteFish quotes s for fish: single quotes, where only \\ and \' are
// escapes.
func QuoteFish(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

// RenderOps renders environment operations as shell code. Variable names
// are validated, values are always quoted.
func RenderOps(sh ShellType, ops []ai.Op) (string, error) {
	var b strings.Builder
	for _, op := range ops {
		if !ai.ValidEnvName(op.Name) {
			return "", fmt.Errorf("refusing to render invalid variable name %q", op.Name)
		}
		switch sh {
		case ShellFish:
			switch {
			case op.Unset && op.Local:
				fmt.Fprintf(&b, "set -q %[1]s; and set -e -g %[1]s\n", op.Name)
			case op.Unset:
				// A universal (set -U) survives 'set -e -g': hide it behind an
				// empty, unexported global so child processes do not see it.
				fmt.Fprintf(&b, "set -q %[1]s; and set -e -g %[1]s\nset -qU %[1]s; and set -gu %[1]s ''\n", op.Name)
			case op.Local:
				fmt.Fprintf(&b, "set -g %s %s\n", op.Name, QuoteFish(op.Value))
			default:
				fmt.Fprintf(&b, "set -gx %s %s\n", op.Name, QuoteFish(op.Value))
			}
		case ShellBash, ShellZsh:
			switch {
			case op.Unset:
				fmt.Fprintf(&b, "unset %s\n", op.Name)
			case op.Local:
				fmt.Fprintf(&b, "%s=%s\n", op.Name, QuotePOSIX(op.Value))
			default:
				fmt.Fprintf(&b, "export %s=%s\n", op.Name, QuotePOSIX(op.Value))
			}
		default:
			return "", fmt.Errorf("unsupported shell type: %s", sh)
		}
	}
	return b.String(), nil
}

// Shortcut is a generated shell function that runs one AI profile.
type Shortcut struct {
	Name     string
	Provider string
	Profile  string
}

// shortcutListVar tracks the functions ctx defined, so a refresh can remove
// shortcuts of deleted profiles without touching anything else.
const shortcutListVar = "__ctx_ai_shortcuts"

// RenderShortcuts renders shortcut functions. Each runs
// 'ctx ai run <provider> <profile> -- <args>'. A shortcut is skipped (with a
// warning on stderr) when its name is already a command, alias, builtin or
// function that ctx did not define, so existing commands are never shadowed.
func RenderShortcuts(sh ShellType, list []Shortcut) (string, error) {
	for _, s := range list {
		if err := ai.ValidateShortcut(s.Name); err != nil {
			return "", err
		}
		if err := ai.ValidateName(s.Profile); err != nil {
			return "", err
		}
		if !ai.ValidEnvName(strings.ReplaceAll(s.Provider, "-", "_")) {
			return "", fmt.Errorf("invalid provider name %q", s.Provider)
		}
	}

	var b strings.Builder
	switch sh {
	case ShellBash, ShellZsh:
		split := "${" + shortcutListVar + "-}"
		if sh == ShellZsh {
			split = "${=" + shortcutListVar + "-}"
		}
		fmt.Fprintf(&b, "for __ctx_n in %s; do unset -f \"$__ctx_n\" 2>/dev/null; done; unset __ctx_n\n", split)
		fmt.Fprintf(&b, "%s=\n", shortcutListVar)
		for _, s := range list {
			fmt.Fprintf(&b, "if ! type %[1]s >/dev/null 2>&1; then\n", s.Name)
			fmt.Fprintf(&b, "    %[1]s() { command ctx ai run %[2]s %[3]s -- \"$@\"; }\n", s.Name, s.Provider, s.Profile)
			fmt.Fprintf(&b, "    %[1]s=\"$%[1]s %[2]s\"\n", shortcutListVar, s.Name)
			fmt.Fprintf(&b, "else\n    echo \"ctx: shortcut '%s' not defined: the name is already in use\" >&2\nfi\n", s.Name)
		}
	case ShellFish:
		fmt.Fprintf(&b, "for __ctx_n in $%s; functions -e $__ctx_n; end; set -e __ctx_n\n", shortcutListVar)
		fmt.Fprintf(&b, "set -g %s\n", shortcutListVar)
		for _, s := range list {
			fmt.Fprintf(&b, "if not type -q %s\n", s.Name)
			fmt.Fprintf(&b, "    function %s --description 'ctx ai run %s %s'\n", s.Name, s.Provider, s.Profile)
			fmt.Fprintf(&b, "        command ctx ai run %s %s -- $argv\n", s.Provider, s.Profile)
			b.WriteString("    end\n")
			fmt.Fprintf(&b, "    set -g -a %s %s\n", shortcutListVar, s.Name)
			fmt.Fprintf(&b, "else\n    echo \"ctx: shortcut '%s' not defined: the name is already in use\" >&2\nend\n", s.Name)
		}
	default:
		return "", fmt.Errorf("unsupported shell type: %s", sh)
	}
	return b.String(), nil
}
