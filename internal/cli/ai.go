// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/vlebo/ctx/internal/ai"
	"github.com/vlebo/ctx/internal/ai/claude"
	"github.com/vlebo/ctx/internal/config"
)

func init() {
	ai.Register(claude.New())
}

// execFn replaces the ctx process with the provider. Tests stub it.
var execFn = syscall.Exec

func newAICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ai",
		Short: "Manage AI coding assistant accounts",
		Long: `Manage AI coding assistant accounts ("profiles") such as several Claude Code
subscriptions, each with its own isolated configuration and login.

  Register:     ctx ai add claude company
  Authenticate: ctx ai login claude company
  Run directly: ctx ai run claude company [-- args...]   (or the claude-company shortcut)
  Activate:     ctx ai use claude company                (this shell only)
  In contexts:  ai: { claude: { profile: company } }

Credentials stay under the assistant's own control: ctx selects the
configuration directory and keeps conflicting API credentials out of the way.`,
	}
	cmd.AddCommand(
		newAIProvidersCmd(),
		newAIDoctorCmd(),
		newAIAddCmd(),
		newAIImportCmd(),
		newAIListCmd(),
		newAIShowCmd(),
		newAILoginCmd(),
		newAILogoutCmd(),
		newAIStatusCmd(),
		newAIUseCmd(),
		newAIDeactivateCmd(),
		newAIRunCmd(),
		newAISelectCmd(),
		newAIDefaultCmd(),
		newAIRemoveCmd(),
		newAISyncCmd(),
		newAIShortcutsCmd(),
	)
	return cmd
}

// aiEnv bundles what AI commands need.
type aiEnv struct {
	mgr   *config.Manager
	store *ai.Store
}

func loadAIEnv() (*aiEnv, error) {
	mgr, err := GetConfigManager()
	if err != nil {
		return nil, err
	}
	return &aiEnv{mgr: mgr, store: ai.NewStore(mgr.ConfigDir())}, nil
}

// profileOf loads the registry and returns provider and profile.
func (e *aiEnv) profileOf(providerName, name string) (ai.Provider, *ai.Registry, *ai.Profile, error) {
	prov, err := ai.GetProvider(providerName)
	if err != nil {
		return nil, nil, nil, err
	}
	reg, err := e.store.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := reg.Get(providerName, name)
	if err != nil {
		return nil, nil, nil, err
	}
	return prov, reg, p, nil
}

// pickProfile resolves "[provider [name]]" arguments to one profile. With
// both given it behaves like profileOf. Otherwise, in a terminal, the user
// picks from the matching profiles (the only one is used directly); without
// a terminal it fails with the exact command to run instead of prompting.
func (e *aiEnv) pickProfile(args []string, command string) (ai.Provider, *ai.Registry, *ai.Profile, error) {
	if len(args) == 2 {
		return e.profileOf(args[0], args[1])
	}
	provider := ""
	if len(args) == 1 {
		provider = args[0]
		if _, err := ai.GetProvider(provider); err != nil {
			return nil, nil, nil, err
		}
	}
	reg, err := e.store.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	profiles := reg.List(provider)
	if len(profiles) == 0 {
		return nil, nil, nil, fmt.Errorf("no AI profiles registered (add one with: ctx ai add claude <name>)")
	}
	if !isInteractive() {
		ids := make([]string, len(profiles))
		for i, p := range profiles {
			ids[i] = p.Provider + " " + p.Name
		}
		return nil, nil, nil, fmt.Errorf("name the profile: ctx ai %s <provider> <name>\nRegistered: %s", command, strings.Join(ids, ", "))
	}
	p := profiles[0]
	if len(profiles) == 1 {
		info("Using %s (the only %s profile)", p.ID(), strings.TrimSpace(provider+" AI"))
	} else if p, err = chooseProfile(reg, provider); err != nil {
		return nil, nil, nil, err
	}
	prov, err := ai.GetProvider(p.Provider)
	if err != nil {
		return nil, nil, nil, err
	}
	return prov, reg, p, nil
}

// target builds the isolated environment for one profile. The child
// environment is the current one with the provider patch applied and the
// AI shell state removed.
func (e *aiEnv) target(prov ai.Provider, p *ai.Profile) (ai.Target, error) {
	dir, err := e.store.PrepareProfileDir(p)
	if err != nil {
		return ai.Target{}, err
	}
	patch, err := prov.Environment(p, dir)
	if err != nil {
		return ai.Target{}, err
	}
	// The markers name the profile actually running, so nested ctx calls and
	// shells started inside it agree with CLAUDE_CONFIG_DIR.
	base := ai.EnvironmentPatch{
		Set:   map[string]string{ai.MarkerName(p.Provider): p.Name, ai.SourceMarkerName(p.Provider): ai.SourceShell},
		Unset: []string{ai.ShellStateEnv},
	}.Apply(os.Environ())
	return ai.Target{Profile: p, Dir: dir, Env: patch.Apply(base)}, nil
}

// aiDisplayName returns a provider's display name, or its key.
func aiDisplayName(provider string) string {
	if prov, err := ai.GetProvider(provider); err == nil {
		return prov.DisplayName()
	}
	return provider
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func sortedStringKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// info prints a diagnostic line on stderr.
func info(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
}

func warn(format string, a ...any) {
	color.New(color.FgYellow).Fprintf(os.Stderr, "⚠ "+format+"\n", a...)
}

func success(format string, a ...any) {
	color.New(color.FgGreen).Fprint(os.Stderr, "✓ ")
	fmt.Fprintf(os.Stderr, format+"\n", a...)
}

// referencingContexts lists contexts whose (inherited) ai: block selects
// provider/name.
func (e *aiEnv) referencingContexts(provider, name string) []string {
	names, err := e.mgr.ListContexts()
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		cfg, err := e.mgr.LoadContext(n)
		if err != nil {
			continue
		}
		if cfg.ActiveAI()[provider] == name {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// resolveRunProfile picks the profile for 'ctx ai run <provider>' without
// an explicit profile: the profile active in this shell (shell-local or
// from the context), then the active context's ai: block, then the
// registry default.
func (e *aiEnv) resolveRunProfile(provider string, reg *ai.Registry) (string, error) {
	if name := os.Getenv(ai.MarkerName(provider)); name != "" {
		if _, err := reg.Get(provider, name); err == nil {
			return name, nil
		}
	}
	if ctxName := os.Getenv("CTX_CURRENT"); ctxName != "" {
		if cfg, err := e.mgr.LoadContext(ctxName); err == nil {
			if name := cfg.ActiveAI()[provider]; name != "" {
				return name, nil
			}
		}
	}
	if entry := reg.Entry(provider); entry != nil && entry.Default != "" {
		return entry.Default, nil
	}
	var names []string
	for _, p := range reg.List(provider) {
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return "", fmt.Errorf("no %s profiles registered (add one with: ctx ai add %s <name>)", provider, provider)
	}
	return "", fmt.Errorf("no %s profile selected: name one (%s) or set a default with 'ctx ai default %s <name>'", provider, strings.Join(names, ", "), provider)
}

func newAIRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run <provider> [profile] [--] [provider args...]",
		Short: "Run an AI assistant with a profile (does not change the shell)",
		Long: `Run the provider's CLI with the given profile. Everything after the profile is
passed to the provider unchanged; an optional "--" separates the two.

The shell and the global provider configuration are not modified, and any
API credentials in the environment are kept from overriding the profile.
ctx replaces itself with the provider process, so stdin/stdout/stderr,
signals and the exit code are the provider's own.

Without a profile, the profile active in this shell is used, then the
active context's, then the default ('ctx ai default').

Examples:
  ctx ai run claude company
  ctx ai run claude personal --continue
  ctx ai run claude company -- -p "Review this repository" --output-format stream-json --verbose`,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
				return cmd.Help()
			}
			providerName, rest := args[0], args[1:]
			profileName := ""
			if len(rest) > 0 && rest[0] != "--" && !strings.HasPrefix(rest[0], "-") {
				profileName, rest = rest[0], rest[1:]
			}
			if len(rest) > 0 && rest[0] == "--" {
				rest = rest[1:]
			}
			return runAIProfile(providerName, profileName, rest)
		},
	}
}

// runAIProfile execs the provider for a profile. It only returns on error.
func runAIProfile(providerName, profileName string, args []string) error {
	env, err := loadAIEnv()
	if err != nil {
		return err
	}
	prov, err := ai.GetProvider(providerName)
	if err != nil {
		return err
	}
	reg, err := env.store.Load()
	if err != nil {
		return err
	}
	if profileName == "" {
		if profileName, err = env.resolveRunProfile(providerName, reg); err != nil {
			return err
		}
	}
	p, err := reg.Get(providerName, profileName)
	if err != nil {
		return err
	}
	t, err := env.target(prov, p)
	if err != nil {
		return err
	}
	path, err := ai.LookPath(prov.Binary())
	if err != nil {
		return fmt.Errorf("%s is not installed or not in PATH", prov.DisplayName())
	}
	argv := append([]string{prov.Binary()}, args...)
	if err := execFn(path, argv, t.Env); err != nil {
		return fmt.Errorf("failed to start %s: %w", prov.DisplayName(), err)
	}
	return nil
}

func newAISelectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "select [provider] [-- provider args...]",
		Short: "Choose a profile interactively and run it",
		Long: `Choose a profile from a list and run the assistant with it, like 'ctx ai run'.
This does not change the current shell; use 'ctx ai use <provider>' to choose
a profile for this shell instead.`,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
				return cmd.Help()
			}
			providerName := ""
			if len(args) > 0 && args[0] != "--" {
				providerName, args = args[0], args[1:]
			}
			if len(args) > 0 && args[0] == "--" {
				args = args[1:]
			}
			if !isInteractive() {
				return fmt.Errorf("'ctx ai select' is interactive; use 'ctx ai run <provider> <profile>' in scripts")
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			if providerName != "" {
				if _, err := ai.GetProvider(providerName); err != nil {
					return err
				}
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			p, err := chooseProfile(reg, providerName)
			if err != nil {
				return err
			}
			return runAIProfile(p.Provider, p.Name, args)
		},
	}
}

// chooseProfile asks the user to pick a profile of provider ("" for any).
func chooseProfile(reg *ai.Registry, provider string) (*ai.Profile, error) {
	profiles := reg.List(provider)
	if len(profiles) == 0 {
		return nil, fmt.Errorf("no AI profiles registered (add one with: ctx ai add claude <name>)")
	}
	options := make([]string, len(profiles))
	for i, p := range profiles {
		label := p.ID()
		if p.Description != "" {
			label += "  " + p.Description
		}
		options[i] = label
	}
	i, err := newPrompter().Choose("Select a profile:", options)
	if err != nil {
		return nil, err
	}
	return profiles[i], nil
}
