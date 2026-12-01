// SPDX-FileCopyrightText: 2026 Vedran Lebo <vedran@flyingpenguin.tech>
// SPDX-License-Identifier: MIT

// Package aitest provides a fake Claude Code executable for tests. A test
// binary installs itself under the name "claude" (see Install) and calls
// MaybeRunMock from TestMain; no real account or network is ever used.
package aitest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Environment variables controlling the mock.
const (
	EnvRecordDir  = "MOCK_CLAUDE_RECORD_DIR"  // where invocation records are written
	EnvExit       = "MOCK_CLAUDE_EXIT"        // exit code of a normal run
	EnvStdout     = "MOCK_CLAUDE_STDOUT"      // text printed to stdout by a normal run
	EnvSleepMS    = "MOCK_CLAUDE_SLEEP_MS"    // how long a normal run takes
	EnvLoginExit  = "MOCK_CLAUDE_LOGIN_EXIT"  // exit code of 'auth login'
	EnvAuthMethod = "MOCK_CLAUDE_AUTH_METHOD" // authMethod reported when logged in
	EnvStatusDir  = "MOCK_CLAUDE_STATUS_DIR"  // configDirectory to report instead of the real one
	EnvStatusRaw  = "MOCK_CLAUDE_STATUS_RAW"  // raw 'auth status' output (old version emulation)
	EnvEchoVars   = "MOCK_CLAUDE_ECHO_VARS"   // comma-separated non-secret vars to record
	EnvEmail      = "MOCK_CLAUDE_EMAIL"       // email reported when logged in (default: <profile dir name>@example.com)
)

// AuthVars are the variables whose presence the mock records.
var AuthVars = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
	"CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_CUSTOM_HEADERS",
}

// Record describes one mock invocation.
type Record struct {
	Start        time.Time         `json:"start"`
	End          time.Time         `json:"end"`
	Echo         map[string]string `json:"echo,omitempty"`
	Cwd          string            `json:"cwd"`
	ConfigDir    string            `json:"config_dir"`
	Signal       string            `json:"signal,omitempty"`
	Args         []string          `json:"args"`
	AuthVarsSeen []string          `json:"auth_vars_seen,omitempty"`
	PID          int               `json:"pid"`
	ExitCode     int               `json:"exit_code"`
	ConfigDirSet bool              `json:"config_dir_set"`
}

const credFile = ".mock-credentials"

// MaybeRunMock runs the mock and exits if the current executable was
// invoked as "claude". Call it first thing in TestMain.
func MaybeRunMock() {
	if filepath.Base(os.Args[0]) != "claude" {
		return
	}
	os.Exit(Run(os.Args[1:]))
}

// Install makes the running test binary available as "claude" in dir by
// symlinking it, so MaybeRunMock takes over when it is executed.
func Install(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return os.Symlink(self, filepath.Join(dir, "claude"))
}

// Run executes the mock with the given arguments and returns the exit code.
func Run(args []string) int {
	rec := Record{Start: time.Now(), Args: args, PID: os.Getpid()}
	rec.Cwd, _ = os.Getwd()
	dir, set := os.LookupEnv("CLAUDE_CONFIG_DIR")
	rec.ConfigDirSet = set
	if !set {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	rec.ConfigDir = dir
	for _, v := range AuthVars {
		if _, ok := os.LookupEnv(v); ok {
			rec.AuthVarsSeen = append(rec.AuthVarsSeen, v)
		}
	}
	if echo := os.Getenv(EnvEchoVars); echo != "" {
		rec.Echo = map[string]string{}
		for _, v := range strings.Split(echo, ",") {
			if val, ok := os.LookupEnv(v); ok {
				rec.Echo[v] = val
			}
		}
	}

	code := dispatch(args, dir, &rec)
	rec.ExitCode = code
	rec.End = time.Now()
	writeRecord(&rec)
	return code
}

func dispatch(args []string, dir string, rec *Record) int {
	if len(args) >= 1 && args[0] == "--version" {
		fmt.Println("9.9.9 (Claude Code)")
		return 0
	}
	if len(args) >= 2 && args[0] == "auth" {
		switch args[1] {
		case "status":
			return status(dir)
		case "login":
			if code := envInt(EnvLoginExit, 0); code != 0 {
				fmt.Fprintln(os.Stderr, "mock: login failed")
				return code
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return 1
			}
			if err := os.WriteFile(filepath.Join(dir, credFile), []byte(strings.Join(args, " ")), 0o600); err != nil {
				return 1
			}
			fmt.Fprintln(os.Stderr, "mock: login successful")
			return 0
		case "logout":
			os.Remove(filepath.Join(dir, credFile))
			fmt.Fprintln(os.Stderr, "mock: logged out")
			return 0
		}
	}

	// Normal (assistant) run.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	if out := os.Getenv(EnvStdout); out != "" {
		fmt.Print(out)
	}
	sleep := time.Duration(envInt(EnvSleepMS, 0)) * time.Millisecond
	select {
	case s := <-sigs:
		rec.Signal = s.String()
		return 128 + int(s.(syscall.Signal))
	case <-time.After(sleep):
	}
	return envInt(EnvExit, 0)
}

func status(dir string) int {
	if raw, ok := os.LookupEnv(EnvStatusRaw); ok {
		fmt.Print(raw)
		return 0
	}
	_, err := os.Stat(filepath.Join(dir, credFile))
	loggedIn := err == nil
	method := "none"
	if loggedIn {
		method = os.Getenv(EnvAuthMethod)
		if method == "" {
			method = "claude.ai"
		}
	}
	reported := dir
	if d := os.Getenv(EnvStatusDir); d != "" {
		reported = d
	}
	status := map[string]any{
		"loggedIn":        loggedIn,
		"authMethod":      method,
		"apiProvider":     "firstParty",
		"configDirectory": reported,
		"loginExpiresAt":  nil,
	}
	if loggedIn {
		email := os.Getenv(EnvEmail)
		if email == "" {
			email = filepath.Base(dir) + "@example.com"
		}
		status["email"] = email
		status["orgName"] = "Mock Org"
		status["subscriptionType"] = "max"
	}
	out, _ := json.MarshalIndent(status, "", "  ")
	fmt.Println(string(out))
	if loggedIn {
		return 0
	}
	return 1
}

func envInt(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func writeRecord(rec *Record) {
	dir := os.Getenv(EnvRecordDir)
	if dir == "" {
		return
	}
	data, _ := json.Marshal(rec)
	name := fmt.Sprintf("%d-%d.json", rec.Start.UnixNano(), rec.PID)
	os.WriteFile(filepath.Join(dir, name), data, 0o600)
}

// ReadRecords loads all records from dir, oldest first.
func ReadRecords(dir string) ([]Record, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var r Record
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}
