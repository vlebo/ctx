// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/vlebo/ctx/internal/ai"
)

type providerJSON struct {
	Capabilities *ai.Capabilities `json:"capabilities,omitempty"`
	Name         string           `json:"name"`
	DisplayName  string           `json:"display_name,omitempty"`
	Path         string           `json:"path,omitempty"`
	Version      string           `json:"version,omitempty"`
	Support      string           `json:"support"`
	Installed    bool             `json:"installed"`
}

func newAIProvidersCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "List AI providers and whether they are installed and supported",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var rows []providerJSON
			for _, name := range ai.ProviderNames() {
				prov, _ := ai.GetProvider(name)
				inst := prov.Detect(context.Background())
				caps := prov.Capabilities()
				rows = append(rows, providerJSON{
					Name: name, DisplayName: prov.DisplayName(), Installed: inst.Installed,
					Path: inst.Path, Version: inst.Version, Support: "supported", Capabilities: &caps,
				})
			}
			var others []string
			for name := range ai.KnownUnimplemented {
				others = append(others, name)
			}
			sort.Strings(others)
			for _, name := range others {
				row := providerJSON{Name: name, Support: "not implemented"}
				if path, err := ai.LookPath(ai.KnownUnimplemented[name]); err == nil {
					row.Installed, row.Path = true, path
				}
				rows = append(rows, row)
			}
			if jsonOut {
				return printJSON(struct {
					Providers []providerJSON `json:"providers"`
				}{rows})
			}
			table := newPlainTable([]string{"PROVIDER", "INSTALLED", "VERSION", "SUPPORT"})
			for _, r := range rows {
				installed, version := "no", "-"
				if r.Installed {
					installed = "yes"
					version = r.Version
					if version == "" {
						version = "detected"
					}
				}
				table.Append([]string{r.Name, installed, version, r.Support})
			}
			table.Render()
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output JSON")
	return cmd
}

type doctorReport struct {
	failed bool
}

func (d *doctorReport) ok(format string, a ...any) {
	color.New(color.FgGreen).Print("  ✓ ")
	fmt.Printf(format+"\n", a...)
}

func (d *doctorReport) warn(format string, a ...any) {
	color.New(color.FgYellow).Print("  ⚠ ")
	fmt.Printf(format+"\n", a...)
}

func (d *doctorReport) fail(format string, a ...any) {
	d.failed = true
	color.New(color.FgRed).Print("  ✗ ")
	fmt.Printf(format+"\n", a...)
}

func newAIDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor [provider]",
		Short: "Diagnose AI provider setup, isolation and profiles",
		Long: `Check the provider installation, that it honours per-profile configuration
directories (using a throw-away directory; no account is touched), the
profile registry and directories, shortcut names, and environment variables
that would otherwise override subscription logins (names only, never values).`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			names := ai.ProviderNames()
			if len(args) == 1 {
				if _, err := ai.GetProvider(args[0]); err != nil {
					return err
				}
				names = args
			}
			d := &doctorReport{}

			fmt.Println("Registry:")
			reg, err := env.store.Load()
			if err != nil {
				d.fail("%v", err)
				reg = nil
			} else if !env.store.Exists() {
				d.ok("no profiles registered yet (%s)", env.store.RegistryPath())
			} else {
				d.ok("%s", env.store.RegistryPath())
				if info, err := os.Stat(env.store.RegistryPath()); err == nil && info.Mode().Perm()&0o077 != 0 {
					d.warn("registry is readable by other users (mode %o); run: chmod 600 %s", info.Mode().Perm(), env.store.RegistryPath())
				}
			}

			for _, name := range names {
				prov, _ := ai.GetProvider(name)
				fmt.Printf("\n%s:\n", prov.DisplayName())
				inst := prov.Detect(context.Background())
				if !inst.Installed {
					d.fail("'%s' not found in PATH", prov.Binary())
				} else {
					d.ok("installed: %s (version %s)", inst.Path, orDash(inst.Version))
					doctorIsolation(d, env, prov)
				}

				var conflicting []string
				for _, v := range ownConfigVars(prov) {
					if _, set := os.LookupEnv(v); set {
						conflicting = append(conflicting, v)
					}
				}
				if len(conflicting) > 0 {
					d.warn("set in this environment and removed for profiles: %s", strings.Join(conflicting, ", "))
				}
				if active := os.Getenv(ai.MarkerName(name)); active != "" {
					d.ok("active in this shell: %s (%s)", active, orDash(os.Getenv(ai.SourceMarkerName(name))))
				}

				if reg == nil {
					continue
				}
				for _, p := range reg.List(name) {
					doctorProfile(d, env, p)
				}
			}
			if d.failed {
				return silentExit(ExitError)
			}
			return nil
		},
	}
}

// doctorIsolation verifies, with a throw-away directory, that the provider
// supports the status command and honours the configuration directory.
func doctorIsolation(d *doctorReport, env *aiEnv, prov ai.Provider) {
	tmp, err := os.MkdirTemp("", "ctx-ai-doctor-")
	if err != nil {
		d.warn("isolation check skipped: %v", err)
		return
	}
	defer os.RemoveAll(tmp)
	probe := &ai.Profile{Provider: prov.Name(), Name: "doctor", AuthMethod: ai.AuthSubscription}
	patch, err := prov.Environment(probe, tmp)
	if err != nil {
		d.fail("%v", err)
		return
	}
	base := ai.EnvironmentPatch{Unset: []string{ai.ShellStateEnv}}.Apply(os.Environ())
	st, err := prov.Status(context.Background(), ai.Target{Profile: probe, Dir: tmp, Env: patch.Apply(base)})
	switch {
	case err != nil:
		d.fail("%v", err)
	case st.State == ai.StateUnauthenticated:
		d.ok("status command works and per-profile configuration directories are honoured")
	default:
		d.warn("a fresh configuration directory reports '%s' (expected unauthenticated): %s", st.State, st.Detail)
	}
}

func doctorProfile(d *doctorReport, env *aiEnv, p *ai.Profile) {
	dir, err := env.store.ConfigDir(p)
	if err != nil {
		d.fail("%s: %v", p.ID(), err)
		return
	}
	label := p.ID()
	switch {
	case p.NativeDefault:
		if _, err := os.Stat(p.ConfigDir); err != nil {
			d.fail("%s: external directory %s: %v", label, p.ConfigDir, err)
		} else {
			d.ok("%s: external, provider default location %s", label, p.ConfigDir)
		}
	case p.External:
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			d.fail("%s: external directory %s is missing", label, dir)
		} else {
			d.ok("%s: external directory %s", label, dir)
		}
	default:
		info, err := os.Lstat(dir)
		switch {
		case os.IsNotExist(err):
			d.warn("%s: directory %s does not exist yet (created on next use)", label, dir)
		case err != nil:
			d.fail("%s: %v", label, err)
		case info.Mode()&os.ModeSymlink != 0:
			d.fail("%s: %s is a symbolic link; ctx refuses to use it", label, dir)
		case info.Mode().Perm()&0o077 != 0:
			d.warn("%s: %s is accessible by other users (mode %o); run: chmod 700 %s", label, dir, info.Mode().Perm(), dir)
		default:
			d.ok("%s: %s", label, dir)
		}
	}
	if p.Alias != "" {
		if path, err := ai.LookPath(p.Alias); err == nil {
			d.warn("%s: shortcut '%s' is shadowed by %s; it will not be defined", label, p.Alias, path)
		}
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
