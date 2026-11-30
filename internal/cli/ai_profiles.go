// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
	"github.com/vlebo/ctx/internal/ai"
)

// aliasOptions are the shortcut flags shared by add and import.
type aliasOptions struct {
	alias   string
	noAlias bool
}

func (o *aliasOptions) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&o.alias, "alias", "", "Shell shortcut name (default <provider>-<profile>)")
	cmd.Flags().BoolVar(&o.noAlias, "no-alias", false, "Do not create a shell shortcut")
}

// checkAlias rejects shortcut names that are invalid, taken by another
// profile, reserved for a provider binary, or already a command in PATH.
func checkAlias(reg *ai.Registry, alias string) error {
	if err := ai.ValidateShortcut(alias); err != nil {
		return err
	}
	if owner := reg.AliasOwner(alias); owner != "" {
		return fmt.Errorf("shortcut %q is already used by %s", alias, owner)
	}
	for _, name := range ai.ProviderNames() {
		if prov, err := ai.GetProvider(name); err == nil && prov.Binary() == alias {
			return fmt.Errorf("shortcut %q would shadow the %s command", alias, prov.DisplayName())
		}
	}
	for _, bin := range ai.KnownUnimplemented {
		if bin == alias {
			return fmt.Errorf("shortcut %q would shadow the %s command", alias, bin)
		}
	}
	if path, err := ai.LookPath(alias); err == nil {
		return fmt.Errorf("shortcut %q would shadow the existing command %s (choose another --alias)", alias, path)
	}
	return nil
}

func defaultAlias(reg *ai.Registry, provider, name string) string {
	pattern := ""
	if entry := reg.Entry(provider); entry != nil {
		pattern = entry.ShortcutPattern
	}
	return ai.ShortcutName(pattern, provider, name)
}

func newAIAddCmd() *cobra.Command {
	var (
		description string
		authMethod  string
		email       string
		noLogin     bool
		sso         bool
		aliasOpts   aliasOptions
	)
	cmd := &cobra.Command{
		Use:   "add [provider] [name]",
		Short: "Register a new AI profile (and optionally log in)",
		Long: `Register a new AI profile with its own isolated configuration directory.

When run in a terminal, missing values are asked for and you are offered to
log in right away. Without a terminal nothing is asked: defaults are used
and login is skipped (run 'ctx ai login' later).

Examples:
  ctx ai add claude
  ctx ai add claude company --description "Company subscription" --alias claude-company
  ctx ai add claude company --no-login`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				// With a single implemented provider there is nothing to choose.
				names := ai.ProviderNames()
				if len(names) != 1 {
					return fmt.Errorf("name the provider: ctx ai add <provider> [name] (supported: %s)", strings.Join(names, ", "))
				}
				args = names
			}
			prov, err := ai.GetProvider(args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("auth") && authMethod != ai.AuthSubscription {
				return fmt.Errorf("auth method %q is not supported: only %q (browser login to your subscription) is available", authMethod, ai.AuthSubscription)
			}
			if aliasOpts.noAlias && cmd.Flags().Changed("alias") {
				return fmt.Errorf("--alias and --no-alias cannot be combined")
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}

			interactive := isInteractive()
			var pr *prompter
			if interactive {
				pr = newPrompter()
			}

			name := ""
			if len(args) == 2 {
				name = args[1]
			} else if interactive {
				if name, err = pr.String("Profile name", ""); err != nil {
					return err
				}
			} else {
				return fmt.Errorf("profile name is required (non-interactive)")
			}
			if err := ai.ValidateName(name); err != nil {
				return err
			}
			if _, err := reg.Get(prov.Name(), name); err == nil {
				return fmt.Errorf("AI profile '%s/%s' already exists", prov.Name(), name)
			}

			if interactive && !cmd.Flags().Changed("description") {
				if description, err = pr.String("Description", ""); err != nil {
					return err
				}
			}
			if interactive {
				fmt.Fprintln(promptOut, "Authentication: browser login (subscription)")
				fmt.Fprintln(promptOut, "Configuration:  fully isolated")
			}

			alias := ""
			switch {
			case aliasOpts.noAlias:
			case cmd.Flags().Changed("alias"):
				alias = aliasOpts.alias
			case interactive:
				create, err := pr.Confirm("Create shell shortcut?", true)
				if err != nil {
					return err
				}
				if create {
					if alias, err = pr.String("Shortcut name", defaultAlias(reg, prov.Name(), name)); err != nil {
						return err
					}
				}
			default:
				alias = defaultAlias(reg, prov.Name(), name)
			}
			if alias != "" {
				if err := checkAlias(reg, alias); err != nil {
					if cmd.Flags().Changed("alias") || interactive {
						return err
					}
					warn("No shortcut created: %v", err)
					alias = ""
				}
			}

			if interactive && !cmd.Flags().Changed("email") {
				if email, err = pr.String("Account email (optional, pre-fills the login page)", ""); err != nil {
					return err
				}
			}

			login := false
			switch {
			case noLogin:
			case interactive:
				if login, err = pr.Confirm("Authenticate now?", true); err != nil {
					return err
				}
			}

			profile := &ai.Profile{
				Name:        name,
				Provider:    prov.Name(),
				Description: description,
				AuthMethod:  ai.AuthSubscription,
				Alias:       alias,
				Email:       email,
				CreatedAt:   time.Now().UTC().Truncate(time.Second),
			}
			var dir string
			var reused bool
			err = env.store.Update(func(r *ai.Registry) error {
				if err := r.Add(profile); err != nil {
					return err
				}
				managed, err := env.store.ManagedDir(prov.Name(), name)
				if err != nil {
					return err
				}
				if entries, err := os.ReadDir(managed); err == nil && len(entries) > 0 {
					reused = true
				}
				dir, err = env.store.EnsureManagedDir(prov.Name(), name)
				return err
			})
			if err != nil {
				return err
			}
			if reused {
				warn("Reusing existing configuration directory %s (left by a removed profile of the same name)", dir)
			}

			if login {
				fmt.Fprintln(os.Stderr)
				if err := aiLogin(env, prov, profile, loginFlags{email: email, sso: sso}); err != nil {
					warn("Profile registered, but login did not complete: %v", err)
					fmt.Fprintf(os.Stderr, "  Retry with: ctx ai login %s %s\n", prov.Name(), name)
				}
			}

			fmt.Println()
			fmt.Printf("Provider:      %s\n", prov.DisplayName())
			fmt.Printf("Profile:       %s\n", name)
			fmt.Printf("Configuration: %s\n", dir)
			if alias != "" {
				fmt.Printf("Shortcut:      %s\n", alias)
			}
			fmt.Println()
			if !login {
				fmt.Printf("Log in:  ctx ai login %s %s\n", prov.Name(), name)
			}
			fmt.Printf("Run:     ctx ai run %s %s\n", prov.Name(), name)
			if alias != "" {
				fmt.Printf("         %s   (defined by the ctx shell hook; in a shell without it run: eval \"$(ctx shell-hook)\")\n", alias)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&description, "description", "", "Profile description")
	cmd.Flags().StringVar(&authMethod, "auth", ai.AuthSubscription, "Authentication method (only 'subscription' is supported)")
	cmd.Flags().StringVar(&email, "email", "", "Account email, used to pre-fill the login page")
	cmd.Flags().BoolVar(&noLogin, "no-login", false, "Register without logging in")
	cmd.Flags().BoolVar(&sso, "sso", false, "Log in with SSO")
	aliasOpts.register(cmd)
	return cmd
}

func newAIImportCmd() *cobra.Command {
	var (
		configDir   string
		reference   bool
		description string
		aliasOpts   aliasOptions
	)
	cmd := &cobra.Command{
		Use:   "import <provider> <name> --config-dir DIR --reference",
		Short: "Register an existing provider configuration directory",
		Long: `Register an existing configuration directory (for example ~/.claude) as an
external profile. Nothing is copied, moved or modified: the profile refers to
the directory in place, and removing the profile only removes the
registration. --purge is refused for external profiles.

Example:
  ctx ai import claude personal --config-dir ~/.claude --reference`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !reference {
				return fmt.Errorf("only --reference is supported: ctx registers the directory in place and never copies credentials")
			}
			if configDir == "" {
				return fmt.Errorf("--config-dir is required")
			}
			if aliasOpts.noAlias && cmd.Flags().Changed("alias") {
				return fmt.Errorf("--alias and --no-alias cannot be combined")
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			prov, err := ai.GetProvider(args[0])
			if err != nil {
				return err
			}
			name := args[1]
			if err := ai.ValidateName(name); err != nil {
				return err
			}
			dir, err := filepath.Abs(expandPath(configDir))
			if err != nil {
				return err
			}
			info, err := os.Stat(dir)
			if err != nil {
				return fmt.Errorf("config directory: %w", err)
			}
			if !info.IsDir() {
				return fmt.Errorf("%s is not a directory", dir)
			}
			if within(env.store.Root(), dir) {
				return fmt.Errorf("%s is managed by ctx; it cannot be imported", dir)
			}
			native := isNativeDefaultDir(prov.Name(), dir)

			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			alias := ""
			switch {
			case aliasOpts.noAlias:
			case cmd.Flags().Changed("alias"):
				alias = aliasOpts.alias
			default:
				alias = defaultAlias(reg, prov.Name(), name)
			}
			if alias != "" {
				if err := checkAlias(reg, alias); err != nil {
					if cmd.Flags().Changed("alias") {
						return err
					}
					warn("No shortcut created: %v", err)
					alias = ""
				}
			}

			profile := &ai.Profile{
				Name:          name,
				Provider:      prov.Name(),
				Description:   description,
				AuthMethod:    ai.AuthSubscription,
				Alias:         alias,
				External:      true,
				ConfigDir:     dir,
				NativeDefault: native,
				CreatedAt:     time.Now().UTC().Truncate(time.Second),
			}
			err = env.store.Update(func(r *ai.Registry) error {
				for _, other := range r.List(prov.Name()) {
					if other.External && sameDirPath(other.ConfigDir, dir) {
						return fmt.Errorf("%s is already registered as %s", dir, other.ID())
					}
				}
				return r.Add(profile)
			})
			if err != nil {
				return err
			}
			success("Registered %s as external profile %s", dir, profile.ID())
			if native {
				fmt.Println("This is the default location; the profile runs Claude Code exactly as it runs without ctx.")
			}
			fmt.Println("ctx will not modify, move or delete this directory.")
			if alias != "" {
				fmt.Printf("Shortcut: %s\n", alias)
			}
			fmt.Printf("Check login: ctx ai status %s %s\n", prov.Name(), name)
			return nil
		},
	}
	cmd.Flags().StringVar(&configDir, "config-dir", "", "Existing configuration directory")
	cmd.Flags().BoolVar(&reference, "reference", false, "Reference the directory in place (required; nothing is copied)")
	cmd.Flags().StringVar(&description, "description", "", "Profile description")
	aliasOpts.register(cmd)
	return cmd
}

// isNativeDefaultDir reports whether dir is the provider's default
// configuration location (~/.claude for Claude Code).
func isNativeDefaultDir(provider, dir string) bool {
	if provider != "claude" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	return sameDirPath(filepath.Join(home, ".claude"), dir)
}

func sameDirPath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// within reports whether path is root or inside it.
func within(root, path string) bool {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// profileJSON is the machine-readable form of a profile. It never contains
// credentials or environment values.
type profileJSON struct {
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	Provider    string     `json:"provider"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	AuthMethod  string     `json:"auth_method"`
	AuthStatus  string     `json:"auth_status"`
	Alias       string     `json:"alias,omitempty"`
	// Shown by 'show' only.
	ConfigDir     string `json:"config_dir,omitempty"`
	ExpectedEmail string `json:"expected_email,omitempty"`
	// Account identity from the last status check, when reported.
	Email            string   `json:"email,omitempty"`
	OrgName          string   `json:"org_name,omitempty"`
	SubscriptionType string   `json:"subscription_type,omitempty"`
	EnvNames         []string `json:"env_names,omitempty"`
	KeepEnv          []string `json:"keep_env,omitempty"`
	Contexts         []string `json:"contexts,omitempty"`
	Managed          bool     `json:"managed"`
	Default          bool     `json:"default"`
	Active           bool     `json:"active"`
	NativeDefault    bool     `json:"native_default,omitempty"`
}

func toProfileJSON(reg *ai.Registry, p *ai.Profile, cache map[string]ai.AuthStatus) profileJSON {
	out := profileJSON{
		Provider:    p.Provider,
		Name:        p.Name,
		Description: p.Description,
		AuthMethod:  p.AuthMethod,
		AuthStatus:  string(ai.StateUnknown),
		Alias:       p.Alias,
		Managed:     !p.External,
		Active:      os.Getenv(ai.MarkerName(p.Provider)) == p.Name,
	}
	if entry := reg.Entry(p.Provider); entry != nil && entry.Default == p.Name {
		out.Default = true
	}
	if st, ok := cache[p.ID()]; ok {
		out.AuthStatus = string(st.State)
		t := st.CheckedAt
		out.CheckedAt = &t
		out.Email, out.OrgName, out.SubscriptionType = st.Email, st.OrgName, st.SubscriptionType
	}
	if !p.CreatedAt.IsZero() {
		t := p.CreatedAt
		out.CreatedAt = &t
	}
	if !p.LastLoginAt.IsZero() {
		t := p.LastLoginAt
		out.LastLoginAt = &t
	}
	return out
}

func newAIListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:     "list [provider]",
		Aliases: []string{"ls"},
		Short:   "List AI profiles",
		Long: `List registered AI profiles. The STATUS column is the last known result and is
not re-checked (no provider is contacted); run 'ctx ai status' to check now.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			provider := ""
			if len(args) == 1 {
				provider = args[0]
				if _, err := ai.GetProvider(provider); err != nil {
					return err
				}
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			cache := env.store.LoadStatusCache()
			profiles := reg.List(provider)

			if jsonOut {
				out := struct {
					Profiles []profileJSON `json:"profiles"`
				}{Profiles: []profileJSON{}}
				for _, p := range profiles {
					out.Profiles = append(out.Profiles, toProfileJSON(reg, p, cache))
				}
				return printJSON(out)
			}

			if len(profiles) == 0 {
				fmt.Println("No AI profiles registered.")
				fmt.Println("Add one with: ctx ai add claude <name>")
				return nil
			}
			table := newPlainTable([]string{"", "PROVIDER", "PROFILE", "AUTH", "STATUS", "ALIAS"})
			for _, p := range profiles {
				pj := toProfileJSON(reg, p, cache)
				marker := " "
				if pj.Active {
					marker = "*"
				}
				name := p.Name
				var tags []string
				if pj.Default {
					tags = append(tags, "default")
				}
				if p.External {
					tags = append(tags, "external")
				}
				if len(tags) > 0 {
					name += " (" + strings.Join(tags, ", ") + ")"
				}
				status := pj.AuthStatus
				if pj.CheckedAt != nil {
					status += " (" + humanAge(*pj.CheckedAt) + ")"
				} else {
					status += " (not checked)"
				}
				alias := p.Alias
				if alias == "" {
					alias = "-"
				}
				table.Append([]string{marker, p.Provider, name, p.AuthMethod, status, alias})
			}
			table.Render()
			fmt.Println()
			fmt.Println("Status is the last known result; run 'ctx ai status' to check now. * = active in this shell")
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output JSON")
	return cmd
}

func newPlainTable(header []string) *tablewriter.Table {
	table := tablewriter.NewWriter(os.Stdout)
	table.SetHeader(header)
	table.SetAutoFormatHeaders(false)
	table.SetBorder(false)
	table.SetHeaderAlignment(tablewriter.ALIGN_LEFT)
	table.SetAlignment(tablewriter.ALIGN_LEFT)
	table.SetCenterSeparator("")
	table.SetColumnSeparator("")
	table.SetRowSeparator("")
	table.SetHeaderLine(false)
	table.SetTablePadding("  ")
	table.SetNoWhiteSpace(true)
	table.SetAutoWrapText(false)
	return table
}

func humanAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "checked just now"
	case d < time.Hour:
		return fmt.Sprintf("checked %dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("checked %dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("checked %dd ago", int(d.Hours()/24))
	}
}

func newAIShowCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "show [provider [name]]",
		Short: "Show an AI profile",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			prov, reg, p, err := env.pickProfile(args, cmd.Name())
			if err != nil {
				return err
			}
			pj := toProfileJSON(reg, p, env.store.LoadStatusCache())
			dir, err := env.store.ConfigDir(p)
			if err != nil {
				return err
			}
			pj.ConfigDir = dir
			pj.NativeDefault = p.NativeDefault
			pj.ExpectedEmail = p.Email
			pj.EnvNames = sortedStringKeys(p.Env)
			pj.KeepEnv = p.KeepEnv
			pj.Contexts = env.referencingContexts(p.Provider, p.Name)
			if jsonOut {
				return printJSON(pj)
			}

			fmt.Printf("Provider:      %s (%s)\n", prov.DisplayName(), p.Provider)
			fmt.Printf("Profile:       %s\n", p.Name)
			if p.Description != "" {
				fmt.Printf("Description:   %s\n", p.Description)
			}
			fmt.Printf("Auth method:   %s\n", p.AuthMethod)
			status := pj.AuthStatus
			if pj.CheckedAt != nil {
				status += " (" + humanAge(*pj.CheckedAt) + ")"
			} else {
				status += " (not checked; run 'ctx ai status')"
			}
			fmt.Printf("Status:        %s\n", status)
			if pj.Email != "" || pj.OrgName != "" {
				account := (ai.AuthStatus{Email: pj.Email, OrgName: pj.OrgName}).Account()
				if pj.SubscriptionType != "" {
					account += ", " + pj.SubscriptionType
				}
				fmt.Printf("Account:       %s (as of the last check)\n", account)
			}
			switch {
			case p.NativeDefault:
				fmt.Printf("Configuration: %s (external, provider default location)\n", p.ConfigDir)
			case p.External:
				fmt.Printf("Configuration: %s (external, never modified by ctx)\n", dir)
			default:
				fmt.Printf("Configuration: %s (managed by ctx)\n", dir)
			}
			if p.Alias != "" {
				fmt.Printf("Shortcut:      %s\n", p.Alias)
			}
			if p.Email != "" {
				fmt.Printf("Expected email: %s (pre-fills login; not verified)\n", p.Email)
			}
			if pj.Default {
				fmt.Println("Default:       yes")
			}
			if pj.Active {
				fmt.Println("Active:        yes (in this shell)")
			}
			if len(pj.EnvNames) > 0 {
				fmt.Printf("Extra env:     %s (values hidden)\n", strings.Join(pj.EnvNames, ", "))
			}
			if len(p.KeepEnv) > 0 {
				fmt.Printf("Keeps env:     %s\n", strings.Join(p.KeepEnv, ", "))
			}
			if len(pj.Contexts) > 0 {
				fmt.Printf("Used by:       %s\n", strings.Join(pj.Contexts, ", "))
			}
			if pj.CreatedAt != nil {
				fmt.Printf("Created:       %s\n", pj.CreatedAt.Local().Format(time.RFC3339))
			}
			if pj.LastLoginAt != nil {
				fmt.Printf("Last login:    %s\n", pj.LastLoginAt.Local().Format(time.RFC3339))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output JSON")
	return cmd
}

func newAIDefaultCmd() *cobra.Command {
	var (
		clear      bool
		activate   bool
		noActivate bool
	)
	cmd := &cobra.Command{
		Use:   "default <provider> [name]",
		Short: "Show or set the default profile of a provider",
		Long: `Show or set the default profile. The default is used by 'ctx ai run <provider>'
when no profile is named and none is active.

It is applied to shells only with --activate-in-shell, and even then only in
shells that have no provider configuration of their own (for example no
CLAUDE_CONFIG_DIR or ANTHROPIC_API_KEY), so an existing setup is never
silently overridden.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if activate && noActivate {
				return fmt.Errorf("--activate-in-shell and --no-activate-in-shell cannot be combined")
			}
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			prov, err := ai.GetProvider(args[0])
			if err != nil {
				return err
			}
			changing := clear || activate || noActivate || len(args) == 2
			if !changing {
				reg, err := env.store.Load()
				if err != nil {
					return err
				}
				entry := reg.Entry(prov.Name())
				if entry == nil || entry.Default == "" {
					fmt.Printf("No default %s profile.\n", prov.Name())
					return nil
				}
				fmt.Printf("%s\n", entry.Default)
				if entry.ActivateDefault {
					info("(applied in shells without their own %s configuration)", prov.DisplayName())
				}
				return nil
			}
			if clear && len(args) == 2 {
				return fmt.Errorf("--clear does not take a profile name")
			}
			var result string
			err = env.store.Update(func(r *ai.Registry) error {
				entry := r.Entry(prov.Name())
				if entry == nil {
					entry = &ai.ProviderEntry{Profiles: map[string]*ai.Profile{}}
					r.Providers[prov.Name()] = entry
				}
				switch {
				case clear:
					entry.Default = ""
					entry.ActivateDefault = false
					result = fmt.Sprintf("Cleared the default %s profile", prov.Name())
					return nil
				case len(args) == 2:
					if _, err := r.Get(prov.Name(), args[1]); err != nil {
						return err
					}
					entry.Default = args[1]
				}
				if entry.Default == "" {
					return fmt.Errorf("no default %s profile set", prov.Name())
				}
				if activate {
					entry.ActivateDefault = true
				}
				if noActivate {
					entry.ActivateDefault = false
				}
				result = fmt.Sprintf("Default %s profile: %s", prov.Name(), entry.Default)
				if entry.ActivateDefault {
					result += " (applied in shells without their own configuration)"
				}
				return nil
			})
			if err != nil {
				return err
			}
			success("%s", result)
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Clear the default profile")
	cmd.Flags().BoolVar(&activate, "activate-in-shell", false, "Also apply the default in new shells (only where no own configuration exists)")
	cmd.Flags().BoolVar(&noActivate, "no-activate-in-shell", false, "Stop applying the default in shells")
	return cmd
}

func newAIRemoveCmd() *cobra.Command {
	var (
		yes   bool
		purge bool
	)
	cmd := &cobra.Command{
		Use:     "remove [provider [name]]",
		Aliases: []string{"rm"},
		Short:   "Remove an AI profile",
		Long: `Remove a profile from ctx. By default only the registration is removed and the
configuration directory (settings, history, login) is kept.

--purge also logs the profile out and permanently deletes its configuration
directory. --purge is refused for external profiles: ctx never deletes a
directory it did not create.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			prov, _, p, err := env.pickProfile(args, cmd.Name())
			if err != nil {
				return err
			}
			if purge && p.External {
				return fmt.Errorf("refusing --purge for external profile %s: ctx never deletes %s (remove it yourself if you really want to)", p.ID(), p.ConfigDir)
			}
			dir, err := env.store.ConfigDir(p)
			if err != nil {
				return err
			}

			fmt.Fprintf(os.Stderr, "This will remove the AI profile %s from ctx.\n", p.ID())
			switch {
			case p.External:
				fmt.Fprintf(os.Stderr, "  The external directory %s is not touched.\n", p.ConfigDir)
			case purge:
				fmt.Fprintf(os.Stderr, "  It will be logged out and %s will be PERMANENTLY DELETED\n", dir)
				fmt.Fprintln(os.Stderr, "  (its settings, session history, memory, plugins and login).")
			default:
				fmt.Fprintf(os.Stderr, "  %s is kept; use --purge to delete it.\n", dir)
			}
			if ctxs := env.referencingContexts(p.Provider, p.Name); len(ctxs) > 0 {
				warn("Used by contexts: %s (they will fail to activate it until updated)", strings.Join(ctxs, ", "))
			}

			if !yes {
				if !isInteractive() {
					return fmt.Errorf("confirmation required: re-run with --yes")
				}
				ok, err := newPrompter().Confirm("Continue?", false)
				if err != nil {
					return err
				}
				if !ok {
					return withExitCode(ExitConfirmDeclined, fmt.Errorf("aborted"))
				}
			}

			if purge {
				// Log out first so no login (for example a macOS Keychain
				// entry keyed to this directory) outlives the directory.
				if prov.Detect(context.Background()).Installed {
					if t, err := env.target(prov, p); err == nil {
						if err := prov.Logout(context.Background(), t); err != nil {
							warn("Logout before purge failed: %v", err)
						}
					}
				} else {
					warn("%s is not installed; could not log out before deleting the directory", prov.DisplayName())
				}
			}

			if err := env.store.Update(func(r *ai.Registry) error {
				return r.Remove(p.Provider, p.Name)
			}); err != nil {
				return err
			}
			_ = env.store.ForgetStatus(p.ID())

			if purge {
				deleted, err := env.store.PurgeManagedDir(p)
				if err != nil {
					return err
				}
				success("Removed %s and deleted %s", p.ID(), deleted)
			} else {
				success("Removed %s", p.ID())
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation")
	cmd.Flags().BoolVar(&purge, "purge", false, "Also log out and delete the profile's configuration directory (managed profiles only)")
	return cmd
}
