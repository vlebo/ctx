// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

// RegistryVersion is the current profiles.yaml schema version.
const RegistryVersion = 1

const (
	registryFile = "profiles.yaml"
	registryLock = "profiles.lock"
)

// Registry is the on-disk profile registry (profiles.yaml).
type Registry struct {
	Providers map[string]*ProviderEntry `yaml:"providers,omitempty"`
	Version   int                       `yaml:"version"`
	// unknownFields is set when the file has fields this version does not
	// know. Such a registry can be read but is never rewritten, so data
	// written by a newer ctx is not silently dropped.
	unknownFields bool
}

// ProviderEntry holds the profiles and defaults of one provider.
type ProviderEntry struct {
	Profiles        map[string]*Profile `yaml:"profiles,omitempty"`
	Default         string              `yaml:"default,omitempty"`
	ShortcutPattern string              `yaml:"shortcut_pattern,omitempty"`
	// ActivateDefault applies the default profile in new shells when the
	// user has no provider configuration of their own in the environment.
	ActivateDefault bool `yaml:"activate_default,omitempty"`
}

// ProfileNotFoundError is returned when a profile is not registered.
type ProfileNotFoundError struct {
	Provider string
	Name     string
}

func (e *ProfileNotFoundError) Error() string {
	return fmt.Sprintf("AI profile '%s/%s' not found (see 'ctx ai list')", e.Provider, e.Name)
}

// Store reads and writes the registry and the managed profile directories.
type Store struct {
	root string // <ctx config dir>/ai
}

// NewStore returns a store rooted at <configDir>/ai.
func NewStore(configDir string) *Store {
	return &Store{root: filepath.Join(configDir, "ai")}
}

// Root returns the AI data directory.
func (s *Store) Root() string { return s.root }

// RegistryPath returns the path of profiles.yaml.
func (s *Store) RegistryPath() string { return filepath.Join(s.root, registryFile) }

// Exists reports whether a registry file exists.
func (s *Store) Exists() bool {
	_, err := os.Lstat(s.RegistryPath())
	return err == nil
}

// Load reads the registry. A missing file yields an empty registry.
func (s *Store) Load() (*Registry, error) {
	data, err := os.ReadFile(s.RegistryPath())
	if err != nil {
		if os.IsNotExist(err) {
			return &Registry{Version: RegistryVersion, Providers: map[string]*ProviderEntry{}}, nil
		}
		return nil, fmt.Errorf("failed to read AI profile registry: %w", err)
	}
	return parseRegistry(data, s.RegistryPath())
}

func parseRegistry(data []byte, path string) (*Registry, error) {
	reg := &Registry{}
	if err := yaml.Unmarshal(data, reg); err != nil {
		return nil, fmt.Errorf("AI profile registry %s is corrupted: %w (fix or move the file; ctx will not overwrite it)", path, err)
	}
	if reg.Version == 0 && len(bytes.TrimSpace(data)) == 0 {
		reg.Version = RegistryVersion
	}
	if reg.Version != RegistryVersion {
		return nil, fmt.Errorf("AI profile registry %s has version %d; this ctx understands version %d (upgrade ctx)", path, reg.Version, RegistryVersion)
	}

	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var probe Registry
	if err := strict.Decode(&probe); err != nil && !errors.Is(err, io.EOF) {
		reg.unknownFields = true
	}

	if reg.Providers == nil {
		reg.Providers = map[string]*ProviderEntry{}
	}
	for prov, entry := range reg.Providers {
		if entry == nil {
			entry = &ProviderEntry{}
			reg.Providers[prov] = entry
		}
		if entry.Profiles == nil {
			entry.Profiles = map[string]*Profile{}
		}
		for name, p := range entry.Profiles {
			if p == nil {
				p = &Profile{}
				entry.Profiles[name] = p
			}
			p.Name = name
			p.Provider = prov
		}
	}
	if err := reg.Validate(); err != nil {
		return nil, fmt.Errorf("AI profile registry %s is invalid: %w", path, err)
	}
	return reg, nil
}

// Validate checks every name, alias and path in the registry so that a
// hand-edited or tampered file cannot point ctx outside its own directories
// or inject shell code through generated shortcuts.
func (r *Registry) Validate() error {
	aliases := map[string]string{}
	for prov, entry := range r.Providers {
		if err := validIdent("provider name", prov); err != nil {
			return err
		}
		if entry.Default != "" {
			if _, ok := entry.Profiles[entry.Default]; !ok {
				return fmt.Errorf("%s: default profile %q is not registered", prov, entry.Default)
			}
		}
		if entry.ShortcutPattern != "" {
			probe := ShortcutName(entry.ShortcutPattern, prov, "x")
			if err := ValidateShortcut(probe); err != nil {
				return fmt.Errorf("%s: shortcut_pattern %q: %w", prov, entry.ShortcutPattern, err)
			}
		}
		for name, p := range entry.Profiles {
			if err := ValidateName(name); err != nil {
				return fmt.Errorf("%s: %w", prov, err)
			}
			if p.AuthMethod != AuthSubscription {
				return fmt.Errorf("%s/%s: unsupported auth_method %q (only %q is supported)", prov, name, p.AuthMethod, AuthSubscription)
			}
			if p.Alias != "" {
				if err := ValidateShortcut(p.Alias); err != nil {
					return fmt.Errorf("%s/%s: %w", prov, name, err)
				}
				if other, dup := aliases[p.Alias]; dup {
					return fmt.Errorf("shortcut %q is used by both %s and %s/%s", p.Alias, other, prov, name)
				}
				aliases[p.Alias] = prov + "/" + name
			}
			if p.External {
				if !filepath.IsAbs(p.ConfigDir) {
					return fmt.Errorf("%s/%s: external profile needs an absolute config_dir", prov, name)
				}
			} else if p.ConfigDir != "" || p.NativeDefault {
				return fmt.Errorf("%s/%s: config_dir and native_default are only allowed on external profiles", prov, name)
			}
			for k := range p.Env {
				if !ValidEnvName(k) {
					return fmt.Errorf("%s/%s: invalid environment variable name %q", prov, name, k)
				}
			}
			for _, k := range p.KeepEnv {
				if !ValidEnvName(k) {
					return fmt.Errorf("%s/%s: invalid keep_env name %q", prov, name, k)
				}
			}
		}
	}
	return nil
}

// Entry returns the entry for provider, or nil.
func (r *Registry) Entry(provider string) *ProviderEntry {
	return r.Providers[provider]
}

// Get returns a registered profile.
func (r *Registry) Get(provider, name string) (*Profile, error) {
	if entry := r.Providers[provider]; entry != nil {
		if p := entry.Profiles[name]; p != nil {
			return p, nil
		}
	}
	return nil, &ProfileNotFoundError{Provider: provider, Name: name}
}

// List returns profiles sorted by provider then name. An empty provider
// lists all providers.
func (r *Registry) List(provider string) []*Profile {
	var out []*Profile
	for prov, entry := range r.Providers {
		if provider != "" && prov != provider {
			continue
		}
		for _, p := range entry.Profiles {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// AliasOwner returns the profile ID that uses alias, or "".
func (r *Registry) AliasOwner(alias string) string {
	for _, p := range r.List("") {
		if p.Alias == alias {
			return p.ID()
		}
	}
	return ""
}

// Add inserts a new profile. It fails if the name or alias is taken.
func (r *Registry) Add(p *Profile) error {
	if err := ValidateName(p.Name); err != nil {
		return err
	}
	entry := r.Providers[p.Provider]
	if entry == nil {
		entry = &ProviderEntry{Profiles: map[string]*Profile{}}
		r.Providers[p.Provider] = entry
	}
	if _, exists := entry.Profiles[p.Name]; exists {
		return fmt.Errorf("AI profile '%s' already exists", p.ID())
	}
	if p.Alias != "" {
		if owner := r.AliasOwner(p.Alias); owner != "" {
			return fmt.Errorf("shortcut %q is already used by %s", p.Alias, owner)
		}
	}
	entry.Profiles[p.Name] = p
	return nil
}

// Remove deletes a profile and clears it as default.
func (r *Registry) Remove(provider, name string) error {
	entry := r.Providers[provider]
	if entry == nil || entry.Profiles[name] == nil {
		return &ProfileNotFoundError{Provider: provider, Name: name}
	}
	delete(entry.Profiles, name)
	if entry.Default == name {
		entry.Default = ""
		entry.ActivateDefault = false
	}
	return nil
}

// Update locks the registry, reloads it, applies fn and writes the result
// atomically. Concurrent ctx processes are serialised by an exclusive lock.
func (s *Store) Update(fn func(*Registry) error) error {
	if err := s.ensureRoot(); err != nil {
		return err
	}
	unlock, err := lockFile(filepath.Join(s.root, registryLock))
	if err != nil {
		return err
	}
	defer unlock()

	reg, err := s.Load()
	if err != nil {
		return err
	}
	if reg.unknownFields {
		return fmt.Errorf("AI profile registry %s contains fields this ctx does not understand; refusing to rewrite it (upgrade ctx)", s.RegistryPath())
	}
	if err := fn(reg); err != nil {
		return err
	}
	if err := reg.Validate(); err != nil {
		return err
	}
	reg.Version = RegistryVersion
	data, err := yaml.Marshal(reg)
	if err != nil {
		return fmt.Errorf("failed to encode AI profile registry: %w", err)
	}
	return writeFileAtomic(s.RegistryPath(), data)
}

// lockFile takes an exclusive advisory lock on path.
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("failed to open lock file %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("failed to lock %s: %w", path, err)
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// writeFileAtomic writes data to a temp file in the same directory, syncs it
// and renames it over path, so readers never see a partial file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("failed to write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("failed to replace %s: %w", path, err)
	}
	return nil
}

// ensureRoot creates <configDir>/ai with mode 0700 and refuses a symlink.
func (s *Store) ensureRoot() error {
	if err := os.MkdirAll(filepath.Dir(s.root), 0o755); err != nil {
		return err
	}
	return ensurePrivateDir(s.root)
}

// ensurePrivateDir creates dir (one level) with mode 0700, or verifies that
// an existing dir is a real directory owned by the current user.
func ensurePrivateDir(dir string) error {
	err := os.Mkdir(dir, 0o700)
	if err != nil && !os.IsExist(err) {
		return fmt.Errorf("failed to create %s: %w", dir, err)
	}
	return checkPrivateDir(dir)
}

// checkPrivateDir verifies that dir is a real directory (not a symlink)
// owned by the current user.
func checkPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to use %s: it is a symbolic link", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to use %s: not a directory", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("refusing to use %s: owned by another user", dir)
	}
	return nil
}

// ManagedDir returns the derived configuration directory of a managed
// profile: <configDir>/ai/<provider>/<name>.
func (s *Store) ManagedDir(provider, name string) (string, error) {
	if err := validIdent("provider name", provider); err != nil {
		return "", err
	}
	if err := ValidateName(name); err != nil {
		return "", err
	}
	dir := filepath.Join(s.root, provider, name)
	// Defence in depth: the validated names cannot contain separators or
	// "..", but verify containment anyway.
	rel, err := filepath.Rel(s.root, dir)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("profile directory escapes %s", s.root)
	}
	return dir, nil
}

// ConfigDir returns the configuration directory a profile uses. For a
// native-default external profile it returns "" (meaning: leave the
// provider's directory variable unset).
func (s *Store) ConfigDir(p *Profile) (string, error) {
	if p.External {
		if p.NativeDefault {
			return "", nil
		}
		return p.ConfigDir, nil
	}
	return s.ManagedDir(p.Provider, p.Name)
}

// EnsureManagedDir creates (or verifies) a managed profile directory with
// mode 0700, refusing symbolic links anywhere under the ctx AI root.
func (s *Store) EnsureManagedDir(provider, name string) (string, error) {
	dir, err := s.ManagedDir(provider, name)
	if err != nil {
		return "", err
	}
	if err := s.ensureRoot(); err != nil {
		return "", err
	}
	if err := ensurePrivateDir(filepath.Join(s.root, provider)); err != nil {
		return "", err
	}
	if err := ensurePrivateDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// PrepareProfileDir makes sure the directory a profile uses is safe to hand
// to the provider. Managed directories are created if missing; external
// directories must already exist and are never modified.
func (s *Store) PrepareProfileDir(p *Profile) (string, error) {
	if !p.External {
		return s.EnsureManagedDir(p.Provider, p.Name)
	}
	dir, err := s.ConfigDir(p)
	if err != nil || dir == "" {
		return dir, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("external configuration directory for %s: %w", p.ID(), err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("external configuration directory for %s is not a directory: %s", p.ID(), dir)
	}
	return dir, nil
}

// PurgeManagedDir permanently deletes a managed profile directory. It
// refuses external profiles, symbolic links and anything outside the root.
func (s *Store) PurgeManagedDir(p *Profile) (string, error) {
	if p.External {
		return "", fmt.Errorf("refusing to delete the external configuration directory of %s", p.ID())
	}
	dir, err := s.ManagedDir(p.Provider, p.Name)
	if err != nil {
		return "", err
	}
	for _, d := range []string{s.root, filepath.Join(s.root, p.Provider)} {
		if err := checkPrivateDir(d); err != nil {
			if os.IsNotExist(err) {
				return dir, nil
			}
			return "", err
		}
	}
	if err := checkPrivateDir(dir); err != nil {
		if os.IsNotExist(err) {
			return dir, nil
		}
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("failed to delete %s: %w", dir, err)
	}
	return dir, nil
}
