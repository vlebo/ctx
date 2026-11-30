// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"sort"
	"strings"
)

// EnvironmentPatch describes how a provider profile changes an environment:
// variables to set and variables to remove. Anything not named is left as is.
type EnvironmentPatch struct {
	Set   map[string]string
	Unset []string
}

// Vars returns every variable name the patch touches, sorted.
func (p EnvironmentPatch) Vars() []string {
	seen := map[string]bool{}
	for k := range p.Set {
		seen[k] = true
	}
	for _, k := range p.Unset {
		seen[k] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Apply returns a copy of environ ("KEY=value" entries) with the patch
// applied. environ itself is not modified.
func (p EnvironmentPatch) Apply(environ []string) []string {
	drop := map[string]bool{}
	for _, k := range p.Unset {
		drop[k] = true
	}
	for k := range p.Set {
		drop[k] = true
	}
	out := make([]string, 0, len(environ)+len(p.Set))
	for _, kv := range environ {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		if drop[name] {
			continue
		}
		out = append(out, kv)
	}
	keys := make([]string, 0, len(p.Set))
	for k := range p.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+p.Set[k])
	}
	return out
}

// With returns a copy of the patch that also sets name=value.
func (p EnvironmentPatch) With(name, value string) EnvironmentPatch {
	set := make(map[string]string, len(p.Set)+1)
	for k, v := range p.Set {
		set[k] = v
	}
	set[name] = value
	unset := make([]string, 0, len(p.Unset))
	for _, k := range p.Unset {
		if k != name {
			unset = append(unset, k)
		}
	}
	return EnvironmentPatch{Set: set, Unset: unset}
}

// LookupEnv finds name in an environ slice.
func LookupEnv(environ []string, name string) (string, bool) {
	prefix := name + "="
	for i := len(environ) - 1; i >= 0; i-- {
		if strings.HasPrefix(environ[i], prefix) {
			return environ[i][len(prefix):], true
		}
	}
	return "", false
}
