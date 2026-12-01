// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/vlebo/ctx/internal/ai"
)

type loginFlags struct {
	email string
	sso   bool
	force bool
}

// isHeadless guesses whether a browser can be opened on this machine.
func isHeadless() bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return true
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" && !isWSL() {
		return true
	}
	return false
}

// aiLogin runs the provider's native login for a profile and reports
// success only after the provider's own status confirms it.
func aiLogin(env *aiEnv, prov ai.Provider, p *ai.Profile, flags loginFlags) error {
	if !prov.Capabilities().BrowserLogin {
		return &ai.UnsupportedError{Provider: prov.DisplayName(), Capability: "browser login"}
	}
	t, err := env.target(prov, p)
	if err != nil {
		return err
	}
	ctx := context.Background()

	current, err := prov.Status(ctx, t)
	if err != nil {
		return err
	}
	if current.State == ai.StateAuthenticated && !flags.force {
		if !isInteractive() {
			success("%s is already authenticated (use --force to log in again)", p.ID())
			_ = env.store.SaveStatus(p.ID(), current)
			return nil
		}
		again, err := newPrompter().Confirm(fmt.Sprintf("%s is already authenticated. Log in again?", p.ID()), false)
		if err != nil {
			return err
		}
		if !again {
			_ = env.store.SaveStatus(p.ID(), current)
			return nil
		}
	}

	email := flags.email
	if email == "" {
		email = p.Email
	}
	headless := isHeadless()
	info("Opening %s authentication for profile %s...", prov.DisplayName(), p.ID())
	if headless {
		info("No local browser detected: open the sign-in link that %s prints in the browser", prov.DisplayName())
		info("where you are signed in to the account for '%s'.", p.Name)
	} else {
		info("Complete authentication in your browser, signed in to the account for '%s'.", p.Name)
		info("If the browser does not open, press 'c' to copy the sign-in link.")
	}
	fmt.Fprintln(os.Stderr)

	if err := prov.Login(ctx, t, ai.LoginOptions{Email: email, SSO: flags.sso, Headless: headless}); err != nil {
		return err
	}

	verified, err := prov.Status(ctx, t)
	_ = env.store.SaveStatus(p.ID(), verified)
	if err != nil {
		return fmt.Errorf("login finished but could not be verified: %w", err)
	}
	if verified.State != ai.StateAuthenticated {
		msg := fmt.Sprintf("login finished but %s reports '%s'", prov.DisplayName(), verified.State)
		if verified.Detail != "" {
			msg += ": " + verified.Detail
		}
		return errors.New(msg)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := env.store.Update(func(r *ai.Registry) error {
		rp, err := r.Get(p.Provider, p.Name)
		if err != nil {
			return err
		}
		rp.LastLoginAt = now
		return nil
	}); err != nil {
		warn("Could not record login time: %v", err)
	}
	fmt.Fprintln(os.Stderr)
	who := verified.Account()
	if who == "" {
		who = verified.Method
	}
	success("Authentication successful (%s, %s)", p.ID(), who)
	if email != "" && verified.Email != "" && !strings.EqualFold(email, verified.Email) {
		warn("Signed in as %s, but %s expects %s. If that is the wrong account, run:", verified.Email, p.ID(), email)
		fmt.Fprintf(os.Stderr, "    ctx ai logout %s %s && ctx ai login %s %s\n", p.Provider, p.Name, p.Provider, p.Name)
	}
	return nil
}

func newAILoginCmd() *cobra.Command {
	var flags loginFlags
	cmd := &cobra.Command{
		Use:   "login [provider [name]]",
		Short: "Log a profile in with the provider's native browser login",
		Long: `Run the provider's own login for this profile (for Claude Code:
'claude auth login --claudeai' with the profile's CLAUDE_CONFIG_DIR). Success
is reported only after 'claude auth status' confirms a subscription login.

ctx never handles the credentials: they are stored by the provider in the
profile's configuration directory (or, on macOS, a Keychain entry keyed to it).`,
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
			return aiLogin(env, prov, p, flags)
		},
	}
	cmd.Flags().StringVar(&flags.email, "email", "", "Pre-fill this email on the login page")
	cmd.Flags().BoolVar(&flags.sso, "sso", false, "Log in with SSO")
	cmd.Flags().BoolVar(&flags.force, "force", false, "Log in again even if already authenticated")
	return cmd
}

func newAILogoutCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "logout [provider [name]]",
		Short: "Log a profile out (other profiles are not affected)",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			prov, _, p, err := env.pickProfile(args, cmd.Name())
			if err != nil {
				return err
			}
			if !prov.Capabilities().NativeLogout {
				return &ai.UnsupportedError{Provider: prov.DisplayName(), Capability: "logout"}
			}
			if p.External && !yes {
				msg := fmt.Sprintf("%s is external: this logs out %s, which %s also uses outside ctx. Continue?", p.ID(), p.ConfigDir, prov.DisplayName())
				if !isInteractive() {
					return fmt.Errorf("%s is an external profile; re-run with --yes to log it out", p.ID())
				}
				ok, err := newPrompter().Confirm(msg, false)
				if err != nil {
					return err
				}
				if !ok {
					return withExitCode(ExitConfirmDeclined, fmt.Errorf("aborted"))
				}
			}
			t, err := env.target(prov, p)
			if err != nil {
				return err
			}
			ctx := context.Background()
			if err := prov.Logout(ctx, t); err != nil {
				return err
			}
			st, err := prov.Status(ctx, t)
			_ = env.store.SaveStatus(p.ID(), st)
			if err != nil {
				return fmt.Errorf("logout finished but could not be verified: %w", err)
			}
			if st.State == ai.StateAuthenticated || st.State == ai.StateMismatch {
				return fmt.Errorf("logout finished but %s still reports '%s'", prov.DisplayName(), st.State)
			}
			success("Logged out %s", p.ID())
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation (external profiles)")
	return cmd
}

// statusJSON is one entry of 'ctx ai status --json'.
type statusJSON struct {
	CheckedAt  time.Time  `json:"checked_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Provider   string     `json:"provider"`
	Name       string     `json:"name"`
	AuthStatus string     `json:"auth_status"`
	Method     string     `json:"provider_auth_method,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	// Account identity, when the provider reports it.
	Email            string `json:"email,omitempty"`
	OrgName          string `json:"org_name,omitempty"`
	SubscriptionType string `json:"subscription_type,omitempty"`
	Active           bool   `json:"active"`
}

func newAIStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status [provider [name]]",
		Short: "Check authentication status (asks the provider)",
		Long: `Check the authentication status of profiles with the provider's own status
command. The result is cached for 'ctx ai list'.

Status values: authenticated, unauthenticated, expired, mismatch (logged in,
but not with a subscription), unsupported, error.

For a single profile the exit code is 0 when authenticated and 1 otherwise.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := loadAIEnv()
			if err != nil {
				return err
			}
			reg, err := env.store.Load()
			if err != nil {
				return err
			}
			var profiles []*ai.Profile
			switch len(args) {
			case 2:
				if _, err := ai.GetProvider(args[0]); err != nil {
					return err
				}
				p, err := reg.Get(args[0], args[1])
				if err != nil {
					return err
				}
				profiles = []*ai.Profile{p}
			case 1:
				if _, err := ai.GetProvider(args[0]); err != nil {
					return err
				}
				profiles = reg.List(args[0])
			default:
				profiles = reg.List("")
			}

			results := make([]statusJSON, len(profiles))
			var wg sync.WaitGroup
			sem := make(chan struct{}, 4)
			for i, p := range profiles {
				wg.Add(1)
				go func(i int, p *ai.Profile) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					results[i] = checkProfileStatus(env, p)
				}(i, p)
			}
			wg.Wait()

			if jsonOut {
				if err := printJSON(struct {
					Profiles []statusJSON `json:"profiles"`
				}{Profiles: append([]statusJSON{}, results...)}); err != nil {
					return err
				}
			} else {
				if len(results) == 0 {
					fmt.Println("No AI profiles registered.")
					fmt.Println("Add one with: ctx ai add claude <name>")
					return nil
				}
				table := newPlainTable([]string{"", "PROVIDER", "PROFILE", "STATUS", "ACCOUNT", "ORG", "PLAN", "DETAIL"})
				for _, r := range results {
					marker := " "
					if r.Active {
						marker = "*"
					}
					detail := r.Detail
					if detail == "" && r.ExpiresAt != nil {
						detail = "sign-in ends " + r.ExpiresAt.Local().Format("2006-01-02")
					}
					table.Append([]string{marker, r.Provider, r.Name, r.AuthStatus, orDash(r.Email), orDash(r.OrgName), orDash(r.SubscriptionType), detail})
				}
				table.Render()
			}
			if len(args) == 2 && results[0].AuthStatus != string(ai.StateAuthenticated) {
				return silentExit(ExitError)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output JSON")
	return cmd
}

func checkProfileStatus(env *aiEnv, p *ai.Profile) statusJSON {
	out := statusJSON{
		Provider: p.Provider,
		Name:     p.Name,
		Active:   os.Getenv(ai.MarkerName(p.Provider)) == p.Name,
	}
	prov, err := ai.GetProvider(p.Provider)
	if err != nil {
		out.AuthStatus, out.Detail, out.CheckedAt = string(ai.StateUnsupported), err.Error(), time.Now().UTC()
		return out
	}
	st := ai.AuthStatus{CheckedAt: time.Now().UTC(), State: ai.StateError}
	if !prov.Capabilities().NativeStatus {
		st.State, st.Detail = ai.StateUnsupported, (&ai.UnsupportedError{Provider: prov.DisplayName(), Capability: "status"}).Error()
	} else if t, err := env.target(prov, p); err != nil {
		st.Detail = err.Error()
	} else {
		st, _ = prov.Status(context.Background(), t)
	}
	_ = env.store.SaveStatus(p.ID(), st)
	out.AuthStatus, out.Method, out.Detail = string(st.State), st.Method, st.Detail
	out.Email, out.OrgName, out.SubscriptionType = st.Email, st.OrgName, st.SubscriptionType
	out.CheckedAt, out.ExpiresAt = st.CheckedAt, st.ExpiresAt
	return out
}
