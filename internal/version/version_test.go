// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package version

import (
	"runtime/debug"
	"testing"
)

func TestFormat(t *testing.T) {
	tests := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{
			name: "no build info",
			info: nil,
			want: "dev (commit: none, built: unknown)",
		},
		{
			name: "devel without vcs data",
			info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want: "dev (commit: none, built: unknown)",
		},
		{
			name: "tagged release",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.1.20"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "8f962bd7b1e0e9be624d5f32896660a275b7fb63"},
					{Key: "vcs.time", Value: "2026-11-30T10:00:00Z"},
					{Key: "vcs.modified", Value: "false"},
				},
			},
			want: "0.1.20 (commit: 8f962bd, built: 2026-11-30T10:00:00Z)",
		},
		{
			name: "dirty checkout",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.1.21-0.20261130100000-8f962bd7b1e0+dirty"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "8f962bd7b1e0e9be624d5f32896660a275b7fb63"},
					{Key: "vcs.time", Value: "2026-11-30T10:00:00Z"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			want: "0.1.21-0.20261130100000-8f962bd7b1e0+dirty (commit: 8f962bd-dirty, built: 2026-11-30T10:00:00Z)",
		},
		{
			name: "short revision is kept as is",
			info: &debug.BuildInfo{
				Main:     debug.Module{Version: "(devel)"},
				Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}},
			},
			want: "dev (commit: abc, built: unknown)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := format(tt.info); got != tt.want {
				t.Errorf("format() = %q, want %q", got, tt.want)
			}
		})
	}
}
