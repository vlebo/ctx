// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

// Package version reports build information using the data the Go toolchain
// embeds in every binary (see runtime/debug.ReadBuildInfo), so no -ldflags are
// needed.
package version

import (
	"fmt"
	"runtime/debug"
	"strings"
)

const shortCommitLen = 7

// String returns a human readable version string for the running binary.
func String() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return format(nil)
	}
	return format(info)
}

// format builds the version string from the given build info. A nil info
// (binary built without module support) yields the "unknown" defaults.
func format(info *debug.BuildInfo) string {
	version, commit, date := "dev", "none", "unknown"

	if info != nil {
		// Main.Version is the module version for `go install pkg@vX.Y.Z`, a
		// pseudo-version for builds from a git checkout (Go 1.24+), or
		// "(devel)" when it cannot be determined.
		if v := info.Main.Version; v != "" && v != "(devel)" {
			version = strings.TrimPrefix(v, "v")
		}

		modified := false
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				commit = s.Value
				if len(commit) > shortCommitLen {
					commit = commit[:shortCommitLen]
				}
			case "vcs.time":
				date = s.Value
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
		if modified && commit != "none" {
			commit += "-dirty"
		}
	}

	return fmt.Sprintf("%s (commit: %s, built: %s)", version, commit, date)
}
