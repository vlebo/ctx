// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newProfile(provider, name string) *Profile {
	return &Profile{Provider: provider, Name: name, AuthMethod: AuthSubscription}
}

func TestRegistry_LoadMissing(t *testing.T) {
	s := NewStore(t.TempDir())
	reg, err := s.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(reg.List("")) != 0 || reg.Version != RegistryVersion {
		t.Errorf("expected empty v%d registry, got %+v", RegistryVersion, reg)
	}
	if s.Exists() {
		t.Error("Load must not create the registry")
	}
}

func TestRegistry_RoundTripAndPermissions(t *testing.T) {
	s := NewStore(t.TempDir())
	err := s.Update(func(r *Registry) error {
		p := newProfile("claude", "company")
		p.Description = "Company"
		p.Alias = "claude-company"
		p.Env = map[string]string{"FOO": "bar"}
		if err := r.Add(p); err != nil {
			return err
		}
		r.Providers["claude"].Default = "company"
		return nil
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	info, err := os.Stat(s.RegistryPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("registry mode = %o, want 600", info.Mode().Perm())
	}
	rootInfo, _ := os.Stat(s.Root())
	if rootInfo.Mode().Perm() != 0o700 {
		t.Errorf("root mode = %o, want 700", rootInfo.Mode().Perm())
	}

	reg, err := s.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	p, err := reg.Get("claude", "company")
	if err != nil {
		t.Fatal(err)
	}
	if p.Description != "Company" || p.Alias != "claude-company" || p.Env["FOO"] != "bar" || p.ID() != "claude/company" {
		t.Errorf("round trip mismatch: %+v", p)
	}
	if reg.Entry("claude").Default != "company" {
		t.Error("default not persisted")
	}
	data, _ := os.ReadFile(s.RegistryPath())
	if strings.Contains(string(data), "config_dir") {
		t.Error("managed profiles must not store config_dir")
	}
}

func TestRegistry_DuplicatesAndAliases(t *testing.T) {
	reg := &Registry{Providers: map[string]*ProviderEntry{}}
	a := newProfile("claude", "company")
	a.Alias = "work"
	if err := reg.Add(a); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(newProfile("claude", "company")); err == nil {
		t.Error("duplicate profile accepted")
	}
	b := newProfile("claude", "personal")
	b.Alias = "work"
	if err := reg.Add(b); err == nil {
		t.Error("duplicate alias accepted")
	}
	// Same name under another provider is fine.
	if err := reg.Add(newProfile("other", "company")); err != nil {
		t.Errorf("same name for another provider rejected: %v", err)
	}
}

func TestRegistry_RemoveClearsDefault(t *testing.T) {
	reg := &Registry{Providers: map[string]*ProviderEntry{}}
	reg.Add(newProfile("claude", "company"))
	reg.Providers["claude"].Default = "company"
	reg.Providers["claude"].ActivateDefault = true
	if err := reg.Remove("claude", "company"); err != nil {
		t.Fatal(err)
	}
	if e := reg.Entry("claude"); e.Default != "" || e.ActivateDefault {
		t.Errorf("default not cleared: %+v", e)
	}
	var nf *ProfileNotFoundError
	if err := reg.Remove("claude", "company"); err == nil || !asNotFound(err, &nf) {
		t.Errorf("expected ProfileNotFoundError, got %v", err)
	}
}

func asNotFound(err error, target **ProfileNotFoundError) bool {
	e, ok := err.(*ProfileNotFoundError)
	*target = e
	return ok
}

func writeRegistry(t *testing.T, s *Store, content string) {
	t.Helper()
	if err := os.MkdirAll(s.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.RegistryPath(), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRegistry_CorruptIsNeverOverwritten(t *testing.T) {
	s := NewStore(t.TempDir())
	corrupt := "version: 1\nproviders: [this is: not valid\n"
	writeRegistry(t, s, corrupt)
	if _, err := s.Load(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("expected corruption error, got %v", err)
	}
	if err := s.Update(func(*Registry) error { return nil }); err == nil {
		t.Fatal("Update succeeded on a corrupt registry")
	}
	data, _ := os.ReadFile(s.RegistryPath())
	if string(data) != corrupt {
		t.Error("corrupt registry was modified")
	}
}

func TestRegistry_Versioning(t *testing.T) {
	s := NewStore(t.TempDir())
	writeRegistry(t, s, "version: 2\n")
	if _, err := s.Load(); err == nil || !strings.Contains(err.Error(), "upgrade ctx") {
		t.Errorf("expected version error, got %v", err)
	}
	writeRegistry(t, s, "")
	if _, err := s.Load(); err != nil {
		t.Errorf("empty registry should load: %v", err)
	}
}

func TestRegistry_UnknownFieldsReadOnly(t *testing.T) {
	s := NewStore(t.TempDir())
	content := "version: 1\nfuture_setting: true\nproviders:\n  claude:\n    profiles:\n      company:\n        auth_method: subscription\n"
	writeRegistry(t, s, content)
	reg, err := s.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := reg.Get("claude", "company"); err != nil {
		t.Error(err)
	}
	if err := s.Update(func(*Registry) error { return nil }); err == nil {
		t.Error("Update must refuse a registry with unknown fields")
	}
	data, _ := os.ReadFile(s.RegistryPath())
	if string(data) != content {
		t.Error("registry with unknown fields was rewritten")
	}
}

func TestRegistry_TamperedContentRejected(t *testing.T) {
	cases := map[string]string{
		"traversal name": "version: 1\nproviders:\n  claude:\n    profiles:\n      ../../evil:\n        auth_method: subscription\n",
		"shell alias":    "version: 1\nproviders:\n  claude:\n    profiles:\n      a:\n        auth_method: subscription\n        alias: 'x; rm -rf ~'\n",
		"bad provider":   "version: 1\nproviders:\n  ../x:\n    profiles: {}\n",
		"relative ext":   "version: 1\nproviders:\n  claude:\n    profiles:\n      a:\n        auth_method: subscription\n        external: true\n        config_dir: rel/dir\n",
		"managed dir":    "version: 1\nproviders:\n  claude:\n    profiles:\n      a:\n        auth_method: subscription\n        config_dir: /etc\n",
		"api key method": "version: 1\nproviders:\n  claude:\n    profiles:\n      a:\n        auth_method: api_key\n",
		"bad env name":   "version: 1\nproviders:\n  claude:\n    profiles:\n      a:\n        auth_method: subscription\n        env:\n          'A;B': x\n",
		"bad default":    "version: 1\nproviders:\n  claude:\n    default: ghost\n    profiles: {}\n",
		"bad pattern":    "version: 1\nproviders:\n  claude:\n    shortcut_pattern: '$(id)-{profile}'\n    profiles: {}\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			s := NewStore(t.TempDir())
			writeRegistry(t, s, content)
			if _, err := s.Load(); err == nil {
				t.Error("tampered registry accepted")
			}
		})
	}
}

func TestRegistry_ConcurrentUpdates(t *testing.T) {
	s := NewStore(t.TempDir())
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- s.Update(func(r *Registry) error {
				return r.Add(newProfile("claude", fmt.Sprintf("p%d", i)))
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Update error: %v", err)
		}
	}
	reg, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reg.List("claude")); got != n {
		t.Errorf("profiles = %d, want %d (lost updates)", got, n)
	}
}

func TestStore_ManagedDirContainment(t *testing.T) {
	s := NewStore(t.TempDir())
	dir, err := s.ManagedDir("claude", "company")
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(s.Root(), "claude", "company") {
		t.Errorf("ManagedDir = %s", dir)
	}
	for _, bad := range maliciousNames {
		if _, err := s.ManagedDir("claude", bad); err == nil {
			t.Errorf("ManagedDir accepted %q", bad)
		}
	}
	if _, err := s.ManagedDir("../x", "company"); err == nil {
		t.Error("ManagedDir accepted a traversal provider")
	}
}

func TestStore_EnsureManagedDir(t *testing.T) {
	s := NewStore(t.TempDir())
	dir, err := s.EnsureManagedDir("claude", "company")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{s.Root(), filepath.Dir(dir), dir} {
		info, err := os.Lstat(d)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Errorf("%s mode = %o, want 700", d, info.Mode().Perm())
		}
	}
	// Idempotent.
	if _, err := s.EnsureManagedDir("claude", "company"); err != nil {
		t.Errorf("second EnsureManagedDir: %v", err)
	}
}

func TestStore_RefusesSymlinks(t *testing.T) {
	base := t.TempDir()
	victim := t.TempDir()
	os.WriteFile(filepath.Join(victim, "keep"), []byte("x"), 0o600)

	t.Run("leaf", func(t *testing.T) {
		s := NewStore(filepath.Join(base, "leaf"))
		if _, err := s.EnsureManagedDir("claude", "seed"); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(s.Root(), "claude", "company")
		if err := os.Symlink(victim, link); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EnsureManagedDir("claude", "company"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("expected symlink refusal, got %v", err)
		}
		if _, err := s.PurgeManagedDir(newProfile("claude", "company")); err == nil {
			t.Error("purge followed a symlink")
		}
		if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
			t.Error("symlink target was modified")
		}
	})

	t.Run("provider dir", func(t *testing.T) {
		s := NewStore(filepath.Join(base, "prov"))
		if err := os.MkdirAll(s.Root(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, filepath.Join(s.Root(), "claude")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EnsureManagedDir("claude", "company"); err == nil {
			t.Error("symlinked provider dir accepted")
		}
		if _, err := s.PurgeManagedDir(newProfile("claude", "keep")); err == nil {
			t.Error("purge through symlinked provider dir allowed")
		}
		if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
			t.Error("symlink target was modified")
		}
	})

	t.Run("root", func(t *testing.T) {
		cfg := filepath.Join(base, "rootcase")
		os.MkdirAll(cfg, 0o755)
		if err := os.Symlink(victim, filepath.Join(cfg, "ai")); err != nil {
			t.Fatal(err)
		}
		s := NewStore(cfg)
		if err := s.Update(func(r *Registry) error { return nil }); err == nil {
			t.Error("symlinked AI root accepted")
		}
	})
}

func TestStore_Purge(t *testing.T) {
	s := NewStore(t.TempDir())
	dir, err := s.EnsureManagedDir("claude", "company")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "projects"), 0o700)
	os.WriteFile(filepath.Join(dir, "projects", "x.jsonl"), []byte("{}"), 0o600)
	other, _ := s.EnsureManagedDir("claude", "personal")

	if _, err := s.PurgeManagedDir(newProfile("claude", "company")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("managed dir not deleted")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("other profile dir affected")
	}

	ext := t.TempDir()
	p := newProfile("claude", "ext")
	p.External, p.ConfigDir = true, ext
	if _, err := s.PurgeManagedDir(p); err == nil {
		t.Error("purge of external profile allowed")
	}
	if _, err := os.Stat(ext); err != nil {
		t.Error("external dir deleted")
	}
}

func TestStore_ConfigDir(t *testing.T) {
	s := NewStore(t.TempDir())
	managed := newProfile("claude", "company")
	if d, _ := s.ConfigDir(managed); d != filepath.Join(s.Root(), "claude", "company") {
		t.Errorf("managed ConfigDir = %s", d)
	}
	ext := newProfile("claude", "ext")
	ext.External, ext.ConfigDir = true, "/some/dir"
	if d, _ := s.ConfigDir(ext); d != "/some/dir" {
		t.Errorf("external ConfigDir = %s", d)
	}
	ext.NativeDefault = true
	if d, _ := s.ConfigDir(ext); d != "" {
		t.Errorf("native default ConfigDir = %q, want empty", d)
	}
}

func TestStatusCache(t *testing.T) {
	s := NewStore(t.TempDir())
	if len(s.LoadStatusCache()) != 0 {
		t.Error("expected empty cache")
	}
	if err := s.SaveStatus("claude/a", AuthStatus{State: StateAuthenticated}); err != nil {
		t.Fatal(err)
	}
	s.SaveStatus("claude/b", AuthStatus{State: StateUnauthenticated})
	c := s.LoadStatusCache()
	if c["claude/a"].State != StateAuthenticated || c["claude/b"].State != StateUnauthenticated {
		t.Errorf("cache = %+v", c)
	}
	s.ForgetStatus("claude/a")
	if _, ok := s.LoadStatusCache()["claude/a"]; ok {
		t.Error("ForgetStatus did not remove entry")
	}
	// A corrupt cache is advisory only.
	os.WriteFile(filepath.Join(s.Root(), statusFile), []byte("{nope"), 0o600)
	if len(s.LoadStatusCache()) != 0 {
		t.Error("corrupt cache should read as empty")
	}
}
