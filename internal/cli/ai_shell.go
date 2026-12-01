// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"fmt"
	"os"
	"sort"

	"github.com/spf13/cobra"
	"github.com/vlebo/ctx/internal/ai"
	"github.com/vlebo/ctx/internal/shell"
)

// shellFlag resolves --shell, defaulting to the detected shell.
func shellFlag(s string) (shell.ShellType, error) {
	if s == "" {
		return shell.DetectShell(), nil
	}
	switch t := shell.ShellType(s); t {
	case shell.ShellBash, shell.ShellZsh, shell.ShellFish:
		return t, nil
	}
	return "", fmt.Errorf("unsupported shell %q (bash, zsh, fish)", s)
}

// loadShellState reads the calling shell's AI state, which the shell hook
// passes in __CTX_AI_STATE for this one invocation. In a sub-shell that
// inherited only the exported markers, the state is reconstructed.
func (e *aiEnv) loadShellState(reg *ai.Registry) *ai.ShellState {
	st, err := ai.DecodeShellState(os.Getenv(ai.ShellStateEnv))
	if err != nil {
		warn("%v (starting from a clean AI shell state)", err)
		st = ai.NewShellState()
	}
	if !st.Empty() {
		return st
	}
	return ai.Reconstruct(os.LookupEnv, ai.ProviderNames(), func(provider, profile string) (ai.EnvironmentPatch, error) {
		prov, err := ai.GetProvider(provider)
		if err != nil {
			return ai.EnvironmentPatch{}, err
		}
		p, err := reg.Get(provider, profile)
		if err != nil {
			// Profile removed meanwhile: a placeholder still yields the
			// variables the provider manages, so they can be cleaned up.
			p = &ai.Profile{Provider: provider, Name: profile, AuthMethod: ai.AuthSubscription}
		}
		dir, err := e.store.ConfigDir(p)
		if err != nil {
			return ai.EnvironmentPatch{}, err
		}
		return prov.Environment(p, dir)
	})
}

// ownConfigVars returns the variables that indicate the user has their own
// provider configuration (everything the provider patch manages).
func ownConfigVars(prov ai.Provider) []string {
	patch, err := prov.Environment(&ai.Profile{Provider: prov.Name(), Name: "probe", AuthMethod: ai.AuthSubscription}, "/nonexistent")
	if err != nil {
		return nil
	}
	return patch.Vars()
}

// originalValue returns a variable's value before ctx managed it.
func originalValue(st *ai.ShellState, name string) (string, bool) {
	if sv, ok := st.Saved[name]; ok {
		if sv.Unknown {
			return "", false
		}
		return sv.Value, sv.Set
	}
	return os.LookupEnv(name)
}

// desiredProfiles applies the precedence rules: shell-local selection, then
// the active context's ai: block, then the opt-in default. Notes are
// diagnostics for stderr.
func (e *aiEnv) desiredProfiles(reg *ai.Registry, st *ai.ShellState) (map[string]ai.Desired, []string, error) {
	var notes []string
	contextName := os.Getenv("CTX_CURRENT")
	var contextAI map[string]string
	if contextName != "" {
		if cfg, err := e.mgr.LoadContext(contextName); err == nil {
			contextAI = cfg.ActiveAI()
		} else {
			notes = append(notes, fmt.Sprintf("could not read context '%s' for AI profiles: %v", contextName, err))
		}
	}

	desired := map[string]ai.Desired{}
	for _, provName := range ai.ProviderNames() {
		prov, _ := ai.GetProvider(provName)
		var p *ai.Profile
		source := ""

		if name := st.Shell[provName]; name != "" {
			if rp, err := reg.Get(provName, name); err == nil {
				p, source = rp, ai.SourceShell
				if want := contextAI[provName]; want != "" && want != name {
					notes = append(notes, fmt.Sprintf("%s: keeping shell profile '%s' (context '%s' uses '%s'; run 'ctx ai deactivate %s' to switch)", prov.DisplayName(), name, contextName, want, provName))
				}
			} else {
				notes = append(notes, fmt.Sprintf("%s: profile '%s' no longer exists; deactivated", prov.DisplayName(), name))
				delete(st.Shell, provName)
			}
		}
		if p == nil {
			if name := contextAI[provName]; name != "" {
				if rp, err := reg.Get(provName, name); err == nil {
					p, source = rp, ai.SourceContext
				} else {
					notes = append(notes, fmt.Sprintf("%s: context '%s' uses unknown profile '%s' (see 'ctx ai list')", prov.DisplayName(), contextName, name))
				}
			}
		}
		if p == nil {
			if entry := reg.Entry(provName); entry != nil && entry.ActivateDefault && entry.Default != "" {
				own := false
				for _, v := range ownConfigVars(prov) {
					if _, set := originalValue(st, v); set {
						own = true
						break
					}
				}
				if !own {
					if rp, err := reg.Get(provName, entry.Default); err == nil {
						p, source = rp, ai.SourceDefault
					}
				}
			}
		}
		if p == nil {
			continue
		}
		dir, err := e.store.PrepareProfileDir(p)
		if err == nil {
			var patch ai.EnvironmentPatch
			if patch, err = prov.Environment(p, dir); err == nil {
				desired[provName] = ai.Desired{Patch: patch, Profile: p.Name, Source: source}
				continue
			}
		}
		// Skip this provider so the rest of the shell is still synced.
		notes = append(notes, fmt.Sprintf("%s: profile '%s' not applied: %v", prov.DisplayName(), p.Name, err))
	}
	return desired, notes, nil
}

// syncShell computes the transition for the calling shell and renders it.
func (e *aiEnv) syncShell(sh shell.ShellType, reg *ai.Registry, st *ai.ShellState) (string, map[string]ai.Desired, error) {
	desired, notes, err := e.desiredProfiles(reg, st)
	for _, n := range notes {
		warn("%s", n)
	}
	if err != nil {
		return "", nil, err
	}
	next, ops, err := ai.Transition(st, os.LookupEnv, desired)
	if err != nil {
		return "", nil, err
	}
	lost := map[string]bool{}
	for _, v := range st.LostOriginals() {
		lost[v] = true
	}
	for v := range next.Saved {
		delete(lost, v)
	}
	if len(lost) > 0 {
		names := make([]string, 0, len(lost))
		for v := range lost {
			names = append(names, v)
		}
		sort.Strings(names)
		warn("original values of %v are not known in this sub-shell; they were unset", names)
	}
	out, err := shell.RenderOps(sh, ops)
	return out, desired, err
}

func newAIUseCmd() *cobra.Command {
	var (
		export bool
		sh     string
	)
	cmd := &cobra.Command{
		Use:   "use <provider> [name]",
		Short: "Use a profile in the current shell",
		Long: `Activate a profile in the current shell only: afterwards the provider's CLI
(for example 'claude') runs with this profile. Other terminals are not
affected, and 'ctx ai deactivate <provider>' restores the previous values.

This needs the ctx shell hook (eval "$(ctx shell-hook)"). Without a name the
profile is chosen interactively. To run a profile once without changing the
shell, use 'ctx ai run'.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !export {
				name := "<name>"
				if len(args) == 2 {
					name = args[1]
				}
				// No eval fallback: without the hook the saved originals would be lost.
				return fmt.Errorf("the ctx shell hook is not loaded in this shell, so it cannot be changed.\n"+
					"Add eval \"$(ctx shell-hook)\" to your shell rc file, or run the profile once with:\n"+
					"  ctx ai run %s %s", args[0], name)
			}
			shType, err := shellFlag(sh)
			if err != nil {
				return err
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			prov, err := ai.GetProvider(args[0])
			if err != nil {
				return err
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			var p *ai.Profile
			if len(args) == 2 {
				if p, err = reg.Get(prov.Name(), args[1]); err != nil {
					return err
				}
			} else {
				if !isInteractive() {
					return fmt.Errorf("profile name is required (non-interactive)")
				}
				if p, err = chooseProfile(reg, prov.Name()); err != nil {
					return err
				}
			}
			st := env.loadShellState(reg)
			st.Shell[prov.Name()] = p.Name
			out, _, err := env.syncShell(shType, reg, st)
			if err != nil {
				return err
			}
			fmt.Print(out)
			success("%s: %s (this shell)", prov.DisplayName(), p.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&export, "export", false, "Print shell code for eval (used by the shell hook)")
	cmd.Flags().StringVar(&sh, "shell", "", "Shell type (bash, zsh, fish)")
	return cmd
}

func newAIDeactivateCmd() *cobra.Command {
	var (
		export bool
		all    bool
		sh     string
	)
	cmd := &cobra.Command{
		Use:   "deactivate [provider]",
		Short: "Stop using a shell-local profile",
		Long: `Undo 'ctx ai use' in the current shell. The variables it changed get their
previous values back (unset variables are unset again). If the active ctx
context selects a profile for the provider, that profile applies again.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !all {
				return fmt.Errorf("name a provider (for example 'ctx ai deactivate claude') or use --all")
			}
			if !export {
				return fmt.Errorf("the ctx shell hook is not loaded in this shell, so it cannot be changed.\n" +
					"Add eval \"$(ctx shell-hook)\" to your shell rc file")
			}
			shType, err := shellFlag(sh)
			if err != nil {
				return err
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				if _, err := ai.GetProvider(args[0]); err != nil {
					return err
				}
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			st := env.loadShellState(reg)
			var targets []string
			if all {
				targets = ai.ProviderNames()
			} else {
				targets = args
			}
			removed := false
			for _, prov := range targets {
				if _, ok := st.Shell[prov]; ok {
					delete(st.Shell, prov)
					removed = true
				}
			}
			out, desired, err := env.syncShell(shType, reg, st)
			if err != nil {
				return err
			}
			fmt.Print(out)
			if !removed {
				info("No shell-local AI profile was active.")
			}
			for _, prov := range targets {
				if d, ok := desired[prov]; ok {
					info("%s: %s (from %s)", aiDisplayName(prov), d.Profile, d.Source)
				} else if removed {
					success("%s: previous environment restored", aiDisplayName(prov))
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&export, "export", false, "Print shell code for eval (used by the shell hook)")
	cmd.Flags().BoolVar(&all, "all", false, "Deactivate all providers")
	cmd.Flags().StringVar(&sh, "shell", "", "Shell type (bash, zsh, fish)")
	return cmd
}

func newAISyncCmd() *cobra.Command {
	var (
		sh        string
		shortcuts bool
		noContext bool
	)
	cmd := &cobra.Command{
		Use:    "sync",
		Short:  "Print shell code that applies the AI profiles for this shell (used by the shell hook)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			shType, err := shellFlag(sh)
			if err != nil {
				return err
			}
			if noContext {
				// The hook is leaving the context: ignore its ai: block.
				_ = os.Unsetenv("CTX_CURRENT")
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			// Fast path: nothing registered and nothing active.
			if !env.store.Exists() && os.Getenv(ai.ShellStateEnv) == "" && !anyMarker() {
				return nil
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			st := env.loadShellState(reg)
			out, _, err := env.syncShell(shType, reg, st)
			if err != nil {
				return err
			}
			if shortcuts {
				s, err := renderShortcuts(shType, reg)
				if err != nil {
					return err
				}
				out += s
			}
			fmt.Print(out)
			return nil
		},
	}
	cmd.Flags().StringVar(&sh, "shell", "", "Shell type (bash, zsh, fish)")
	cmd.Flags().BoolVar(&shortcuts, "shortcuts", false, "Also (re)define profile shortcuts")
	cmd.Flags().BoolVar(&noContext, "no-context", false, "Ignore the active context (used while deactivating it)")
	return cmd
}

func anyMarker() bool {
	for _, p := range ai.ProviderNames() {
		if os.Getenv(ai.MarkerName(p)) != "" {
			return true
		}
	}
	return false
}

func renderShortcuts(sh shell.ShellType, reg *ai.Registry) (string, error) {
	var list []shell.Shortcut
	for _, p := range reg.List("") {
		if p.Alias == "" {
			continue
		}
		if _, err := ai.GetProvider(p.Provider); err != nil {
			continue
		}
		list = append(list, shell.Shortcut{Name: p.Alias, Provider: p.Provider, Profile: p.Name})
	}
	return shell.RenderShortcuts(sh, list)
}

func newAIShortcutsCmd() *cobra.Command {
	var sh string
	cmd := &cobra.Command{
		Use:    "shortcuts",
		Short:  "Print shell functions for profile shortcuts (used by the shell hook)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			shType, err := shellFlag(sh)
			if err != nil {
				return err
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			out, err := renderShortcuts(shType, reg)
			if err != nil {
				return err
			}
			fmt.Print(out)
			return nil
		},
	}
	cmd.Flags().StringVar(&sh, "shell", "", "Shell type (bash, zsh, fish)")
	return cmd
}
