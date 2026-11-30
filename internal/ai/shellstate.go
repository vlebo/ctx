// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package ai

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Activation sources, from highest to lowest precedence (after explicit
// 'ctx ai run', which never touches the shell).
const (
	SourceShell   = "shell"   // ctx ai use
	SourceContext = "context" // ai: block of the active ctx context
	SourceDefault = "default" // registry default with activate_default
)

// ShellStateVar is the shell variable holding the encoded ShellState. The
// shell hook keeps it unexported, so child processes (including the AI
// assistant itself) never inherit the saved original values. It is handed to
// ctx for a single invocation as ShellStateEnv.
const (
	ShellStateVar = "__ctx_ai_state"
	ShellStateEnv = "__CTX_AI_STATE"
)

// SavedVar is the value a variable had before ctx first managed it.
type SavedVar struct {
	Value string `json:"v,omitempty"`
	Set   bool   `json:"s,omitempty"`
	// Unknown means the original value could not be recovered (for example
	// in a sub-shell that inherited the managed values but not the state).
	Unknown bool `json:"u,omitempty"`
}

// Applied records what ctx currently applies for one provider.
type Applied struct {
	Profile string   `json:"p"`
	Source  string   `json:"src"`
	Vars    []string `json:"vars"`
}

// ShellState is the per-shell AI activation state.
type ShellState struct {
	// Saved holds original values, captured once when a variable first
	// becomes managed and dropped when it is restored.
	Saved map[string]SavedVar `json:"saved,omitempty"`
	// Shell holds explicit 'ctx ai use' selections (provider to profile).
	Shell map[string]string `json:"shell,omitempty"`
	// Applied holds the profiles currently in effect.
	Applied map[string]Applied `json:"applied,omitempty"`
}

// Desired is the profile that should be in effect for one provider.
type Desired struct {
	Profile string
	Source  string
	Patch   EnvironmentPatch
}

// Op is one shell instruction produced by a transition.
type Op struct {
	Name  string
	Value string
	Unset bool
	// Local marks a non-exported shell variable.
	Local bool
}

// NewShellState returns an empty state.
func NewShellState() *ShellState {
	return &ShellState{Saved: map[string]SavedVar{}, Shell: map[string]string{}, Applied: map[string]Applied{}}
}

// DecodeShellState parses an encoded state; "" yields an empty state.
func DecodeShellState(s string) (*ShellState, error) {
	st := NewShellState()
	if s == "" {
		return st, nil
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid AI shell state: %w", err)
	}
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("invalid AI shell state: %w", err)
	}
	if st.Saved == nil {
		st.Saved = map[string]SavedVar{}
	}
	if st.Shell == nil {
		st.Shell = map[string]string{}
	}
	if st.Applied == nil {
		st.Applied = map[string]Applied{}
	}
	for name := range st.Saved {
		if !ValidEnvName(name) {
			return nil, fmt.Errorf("invalid AI shell state: bad variable name %q", name)
		}
	}
	for _, a := range st.Applied {
		for _, v := range a.Vars {
			if !ValidEnvName(v) {
				return nil, fmt.Errorf("invalid AI shell state: bad variable name %q", v)
			}
		}
	}
	return st, nil
}

// Empty reports whether nothing is active or remembered.
func (st *ShellState) Empty() bool {
	return len(st.Saved) == 0 && len(st.Shell) == 0 && len(st.Applied) == 0
}

// Encode serialises the state ("" when empty).
func (st *ShellState) Encode() string {
	if st.Empty() {
		return ""
	}
	data, _ := json.Marshal(st)
	return base64.StdEncoding.EncodeToString(data)
}

// MarkerName is the exported variable naming the active profile of a
// provider, for example CTX_AI_CLAUDE. It never holds secrets.
func MarkerName(provider string) string {
	return "CTX_AI_" + strings.ToUpper(strings.ReplaceAll(provider, "-", "_"))
}

// SourceMarkerName names the exported variable holding the activation
// source (shell, context or default).
func SourceMarkerName(provider string) string {
	return MarkerName(provider) + "_SOURCE"
}

// Transition computes the shell operations that move the shell from state
// st to the desired profiles. getenv reads the shell's current environment.
// It returns the new state and the operations, in order.
func Transition(st *ShellState, getenv func(string) (string, bool), desired map[string]Desired) (*ShellState, []Op, error) {
	next := NewShellState()
	for k, v := range st.Saved {
		next.Saved[k] = v
	}
	for k, v := range st.Shell {
		next.Shell[k] = v
	}

	oldVars := map[string]bool{}
	for _, a := range st.Applied {
		for _, v := range a.Vars {
			oldVars[v] = true
		}
	}

	owner := map[string]string{}
	for _, prov := range sortedKeys(desired) {
		for _, v := range desired[prov].Patch.Vars() {
			if other, ok := owner[v]; ok {
				return nil, nil, fmt.Errorf("AI providers %s and %s both manage %s", other, prov, v)
			}
			owner[v] = prov
		}
	}

	var ops []Op

	// Capture originals of newly managed variables (once).
	for _, v := range sortedKeys(owner) {
		if _, saved := next.Saved[v]; saved {
			continue
		}
		if oldVars[v] {
			// Managed before but its original was lost; never treat a
			// managed value as an original.
			next.Saved[v] = SavedVar{Unknown: true}
			continue
		}
		val, ok := getenv(v)
		next.Saved[v] = SavedVar{Value: val, Set: ok}
	}

	// Restore variables that are no longer managed.
	for _, v := range sortedKeys(oldVars) {
		if _, still := owner[v]; still {
			continue
		}
		sv, ok := next.Saved[v]
		switch {
		case ok && sv.Set && !sv.Unknown:
			ops = append(ops, Op{Name: v, Value: sv.Value})
		default:
			ops = append(ops, Op{Name: v, Unset: true})
		}
		delete(next.Saved, v)
	}

	// Drop markers of providers that are no longer active.
	for _, prov := range sortedKeys(st.Applied) {
		if _, ok := desired[prov]; !ok {
			ops = append(ops, Op{Name: MarkerName(prov), Unset: true}, Op{Name: SourceMarkerName(prov), Unset: true})
		}
	}

	// Apply desired profiles.
	for _, prov := range sortedKeys(desired) {
		d := desired[prov]
		for _, v := range d.Patch.Vars() {
			if val, set := d.Patch.Set[v]; set {
				ops = append(ops, Op{Name: v, Value: val})
			} else {
				ops = append(ops, Op{Name: v, Unset: true})
			}
		}
		ops = append(ops, Op{Name: MarkerName(prov), Value: d.Profile}, Op{Name: SourceMarkerName(prov), Value: d.Source})
		next.Applied[prov] = Applied{Profile: d.Profile, Source: d.Source, Vars: d.Patch.Vars()}
	}

	// Saved values only matter while something is managed.
	if len(next.Applied) == 0 {
		next.Saved = map[string]SavedVar{}
	}

	if enc := next.Encode(); enc != "" {
		ops = append(ops, Op{Name: ShellStateVar, Value: enc, Local: true})
	} else if !st.Empty() {
		ops = append(ops, Op{Name: ShellStateVar, Unset: true, Local: true})
	}
	return next, ops, nil
}

// LostOriginals lists managed variables whose original value is unknown.
func (st *ShellState) LostOriginals() []string {
	var out []string
	for k, v := range st.Saved {
		if v.Unknown {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Reconstruct rebuilds the state of a shell that inherited the exported
// markers but not the unexported state variable, for example a sub-shell
// started from an activated shell. The original values are unknowable
// there, so every managed variable is marked Unknown and is unset (not
// restored) when the profile is later deactivated.
func Reconstruct(getenv func(string) (string, bool), providers []string, patchFor func(provider, profile string) (EnvironmentPatch, error)) *ShellState {
	st := NewShellState()
	for _, prov := range providers {
		profile, ok := getenv(MarkerName(prov))
		if !ok || profile == "" {
			continue
		}
		source, _ := getenv(SourceMarkerName(prov))
		switch source {
		case SourceShell, SourceContext, SourceDefault:
		default:
			source = SourceShell
		}
		patch, err := patchFor(prov, profile)
		if err != nil {
			continue
		}
		vars := patch.Vars()
		for _, v := range vars {
			st.Saved[v] = SavedVar{Unknown: true}
		}
		st.Applied[prov] = Applied{Profile: profile, Source: source, Vars: vars}
		if source == SourceShell {
			st.Shell[prov] = profile
		}
	}
	return st
}
