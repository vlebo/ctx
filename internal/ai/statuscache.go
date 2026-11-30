// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	statusFile = "status.json"
	statusLock = "status.lock"
)

// LoadStatusCache returns the last known status of each profile, keyed by
// "provider/name". It never contacts a provider. A missing or unreadable
// cache yields an empty map: the cache is advisory only.
func (s *Store) LoadStatusCache() map[string]AuthStatus {
	out := map[string]AuthStatus{}
	data, err := os.ReadFile(filepath.Join(s.root, statusFile))
	if err != nil {
		return out
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]AuthStatus{}
	}
	return out
}

// SaveStatus records the status of one profile in the cache.
func (s *Store) SaveStatus(id string, st AuthStatus) error {
	return s.updateStatusCache(func(m map[string]AuthStatus) { m[id] = st })
}

// ForgetStatus removes a profile from the cache.
func (s *Store) ForgetStatus(id string) error {
	return s.updateStatusCache(func(m map[string]AuthStatus) { delete(m, id) })
}

func (s *Store) updateStatusCache(fn func(map[string]AuthStatus)) error {
	if err := s.ensureRoot(); err != nil {
		return err
	}
	unlock, err := lockFile(filepath.Join(s.root, statusLock))
	if err != nil {
		return err
	}
	defer unlock()
	m := s.LoadStatusCache()
	fn(m)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.root, statusFile), data)
}
