// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/mattn/go-isatty"
)

// Prompt I/O. Prompts are written to stderr so that commands whose stdout
// is evaluated by the shell hook (for example 'ctx ai use') can still ask.
var (
	promptIn  io.Reader = os.Stdin
	promptOut io.Writer = os.Stderr
	// isInteractive reports whether prompting is allowed: both stdin and
	// stderr must be terminals. Commands never prompt otherwise.
	isInteractive = func() bool {
		return isTerminal(os.Stdin) && isTerminal(os.Stderr)
	}
)

func isTerminal(f *os.File) bool {
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}

// errPromptCancelled is returned when input ends (Ctrl-D) during a prompt.
var errPromptCancelled = errors.New("cancelled")

type prompter struct {
	r *bufio.Reader
}

func newPrompter() *prompter {
	return &prompter{r: bufio.NewReader(promptIn)}
}

func (p *prompter) line() (string, error) {
	s, err := p.r.ReadString('\n')
	if err != nil && (s == "" || !errors.Is(err, io.EOF)) {
		return "", errPromptCancelled
	}
	return strings.TrimSpace(s), nil
}

// String asks for a value; an empty answer returns def.
func (p *prompter) String(label, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(promptOut, "%s [%s]: ", label, def)
	} else {
		fmt.Fprintf(promptOut, "%s: ", label)
	}
	s, err := p.line()
	if err != nil {
		return "", err
	}
	if s == "" {
		return def, nil
	}
	return s, nil
}

// Confirm asks a yes/no question.
func (p *prompter) Confirm(label string, def bool) (bool, error) {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		fmt.Fprintf(promptOut, "%s [%s]: ", label, hint)
		s, err := p.line()
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}

// Choose asks the user to pick one option by number.
func (p *prompter) Choose(label string, options []string) (int, error) {
	if len(options) == 0 {
		return -1, errors.New("nothing to choose from")
	}
	fmt.Fprintf(promptOut, "%s\n", label)
	for i, o := range options {
		fmt.Fprintf(promptOut, "  %d) %s\n", i+1, o)
	}
	for {
		fmt.Fprintf(promptOut, "Choice [1-%d]: ", len(options))
		s, err := p.line()
		if err != nil {
			return -1, err
		}
		n, err := strconv.Atoi(s)
		if err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
	}
}
