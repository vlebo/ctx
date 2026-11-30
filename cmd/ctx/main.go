// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

// Package main is the entry point for the ctx CLI tool.
package main

import (
	"github.com/vlebo/ctx/internal/cli"
	"github.com/vlebo/ctx/internal/version"
)

func main() {
	cli.Version = version.String()
	cli.Execute()
}
