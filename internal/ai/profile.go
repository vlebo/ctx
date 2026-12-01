// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

// Package ai manages AI coding assistant accounts ("profiles") for ctx.
//
// A profile is a named, independently authenticated account of one provider
// (for example claude/company). Credentials always stay under the provider's
// own control: ctx only selects which provider configuration directory a
// process uses and keeps conflicting authentication variables out of its way.
package ai

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// AuthSubscription is the only authentication method supported in this
// version: the provider's native browser login tied to a subscription.
const AuthSubscription = "subscription"

// maxNameLen bounds profile names and shortcut names.
const maxNameLen = 63

var (
	nameRe    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
	envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// reservedNames cannot be used as profile names because they have special
// meaning on the command line or in configuration files.
var reservedNames = map[string]bool{
	"default": true,
	"none":    true,
	"all":     true,
}

// reservedShortcuts cannot be used as shortcut names because they would
// shadow ctx itself or a provider binary.
var reservedShortcuts = map[string]bool{
	"ctx": true,
}

// Profile is one registered AI account.
type Profile struct {
	CreatedAt   time.Time         `yaml:"created_at,omitempty"`
	LastLoginAt time.Time         `yaml:"last_login_at,omitempty"`
	Env         map[string]string `yaml:"env,omitempty"`
	// Name and Provider are filled in from the registry keys.
	Name        string `yaml:"-"`
	Provider    string `yaml:"-"`
	Description string `yaml:"description,omitempty"`
	AuthMethod  string `yaml:"auth_method"`
	Alias       string `yaml:"alias,omitempty"`
	// Email is supplied by the user to pre-fill the login page. It is never
	// treated as verified identity.
	Email string `yaml:"email,omitempty"`
	// ConfigDir is only stored for external profiles. Managed profile
	// directories are derived from the ctx configuration directory.
	ConfigDir string   `yaml:"config_dir,omitempty"`
	KeepEnv   []string `yaml:"keep_env,omitempty"`
	// External marks a configuration directory that ctx did not create.
	// ctx never deletes or modifies it.
	External bool `yaml:"external,omitempty"`
	// NativeDefault marks an external profile that points at the provider's
	// own default location. It is used by leaving the provider's directory
	// variable unset rather than setting it.
	NativeDefault bool `yaml:"native_default,omitempty"`
}

// ID returns "provider/name".
func (p *Profile) ID() string {
	return p.Provider + "/" + p.Name
}

// ValidateName checks a profile name.
func ValidateName(name string) error {
	if err := validIdent("profile name", name); err != nil {
		return err
	}
	if reservedNames[strings.ToLower(name)] {
		return fmt.Errorf("profile name %q is reserved", name)
	}
	return nil
}

// ValidateShortcut checks a shell shortcut name.
func ValidateShortcut(name string) error {
	if err := validIdent("shortcut name", name); err != nil {
		return err
	}
	if reservedShortcuts[name] {
		return fmt.Errorf("shortcut name %q is reserved", name)
	}
	return nil
}

// ValidEnvName reports whether name is a safe environment variable name.
func ValidEnvName(name string) bool {
	return envNameRe.MatchString(name)
}

func validIdent(what, name string) error {
	if name == "" {
		return fmt.Errorf("%s is required", what)
	}
	if len(name) > maxNameLen {
		return fmt.Errorf("%s %q is too long (max %d characters)", what, name, maxNameLen)
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid %s %q: use letters, digits, '-' and '_', starting with a letter or digit", what, name)
	}
	return nil
}

// ShortcutName expands a shortcut pattern such as "{provider}-{profile}".
func ShortcutName(pattern, provider, profile string) string {
	if pattern == "" {
		pattern = DefaultShortcutPattern
	}
	r := strings.NewReplacer("{provider}", provider, "{profile}", profile)
	return r.Replace(pattern)
}

// DefaultShortcutPattern is used when a provider has no shortcut_pattern.
const DefaultShortcutPattern = "{provider}-{profile}"
