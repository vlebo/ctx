// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vlebo/ctx/internal/ai/aitest"
)

// TestMain lets the test binary double as the real executables used by
// integration tests: invoked as "claude" it is the mock Claude Code, invoked
// as "ctx" it is ctx itself. No separate build step is needed and the race
// detector covers both.
func TestMain(m *testing.M) {
	aitest.MaybeRunMock()
	if filepath.Base(os.Args[0]) == "ctx" {
		Execute()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
