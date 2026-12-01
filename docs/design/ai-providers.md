# Design: AI provider and account management (`ctx ai`)

Status: **approved and implemented** (all decisions in section 16 accepted on 2026-11-30)
Date: 2026-11-30
User documentation: [AI Assistant Profiles](../features/ai.md). Implementation notes: section 17.

---

## 0. Verified facts this plan depends on

Checked against the installed CLI (Claude Code 2.1.332) and the docs at
code.claude.com (authentication, env-vars, cli-reference) on 2026-11-30.

| Fact | Source |
|------|--------|
| `claude auth login [--claudeai\|--console] [--email <e>] [--sso]`, `claude auth logout`, `claude auth status [--json\|--text]` exist | `claude auth --help`, CLI reference |
| `auth status` exits **0 if logged in, 1 if not**. JSON is the default output | CLI reference, observed |
| Status JSON has `loggedIn`, `authMethod` (`none`, `claude.ai`, `oauth_token`, `api_key`, `api_key_helper`, `third_party`), `configDirectory` (v2.1.268+), `loginExpiresAt` (v2.1.318+) | docs, observed |
| `CLAUDE_CONFIG_DIR` relocates settings, history, plugins **and** `.credentials.json`. On macOS the Keychain entry is keyed to the directory, so separate directories hold separate logins | authentication docs |
| Docs recommend one config dir per account for multiple accounts | authentication docs |
| **Exception:** separate dirs do *not* keep two keyless Console sign-ins apart, because those are stored outside the config dir | authentication docs |
| Credential precedence: cloud provider flags (`CLAUDE_CODE_USE_*`), then `ANTHROPIC_AUTH_TOKEN`, then `ANTHROPIC_API_KEY`, then `apiKeyHelper`, then `CLAUDE_CODE_OAUTH_TOKEN`, then `ANTHROPIC_PROFILE`/federation, then subscription `/login` | authentication docs |
| `CLAUDE_CODE_OAUTH_REFRESH_TOKEN` makes `claude auth login` exchange that token **instead of opening a browser** (wrong-account risk) | env-vars docs |
| `CLAUDE_CODE_FULL_SIGN_IN_LINK=1` prints the full login URL (v2.1.330+). In the browser flow, `c` copies the URL | env-vars / auth docs |
| There is **no documented way to choose a browser** for login (no `BROWSER` support documented) | docs are silent |
| No minimum version is documented for `claude auth *` | docs are silent |
| `auth status` on a fresh dir creates `.claude.json`, `backups/` and a lock dir inside it | observed |

Still to verify (needs a real account; part of the manual acceptance run, see 11.5):
- Which identity fields (for example email) `auth status --json` adds when logged in. The docs don't list any, so V1 will not depend on them.
- Whether `CLAUDE_CONFIG_DIR=$HOME/.claude` behaves exactly like leaving it unset. The default layout keeps `~/.claude.json` *outside* `~/.claude`, and on macOS the Keychain key depends on the directory. Until this is verified, the plan treats the native default location specially (see 7.4).

---

## 1. Current architecture summary

```
cmd/ctx/main.go            build info, cli.Execute()
internal/cli/              every cobra command plus per-integration "switchX" functions
  root.go                  command registration, GetConfigManager()
  use.go                   ctx use: validate, confirm, switchContext() (VPN, clouds, k8s,
                           vault, git, docker, npm, tunnels, secrets), WriteEnvFile
  deactivate.go            ctx deactivate [--export]: prints "unset X" for a fixed list
  init.go                  ctx init, ctx shell-hook
  browser*.go              Chrome/Firefox profile discovery and opening (incl. WSL)
  secrets.go               Bitwarden/1Password/Vault/AWS/GCP secret resolution
  exitcode.go              documented exit codes 0..4
internal/config/           types (ContextConfig, AppConfig), Manager (paths, load/save,
                           inheritance via mergo, ${VAR} expansion, GenerateEnvVars,
                           keyring-backed token storage via zalando/go-keyring)
internal/shell/            shell-hook templates for bash, zsh, fish; prompt helpers
internal/ssh, internal/cloud
test/e2e/run_tests.sh      bash e2e suite run in CI after `ctx init`
```

How the pieces work today:

- **No provider interface.** Each integration is a typed config struct, a `switchX()` function in `internal/cli`, and a hardcoded block in `Manager.GenerateEnvVars`.
- **Config dir:** fixed at `~/.config/ctx` (`config.DefaultConfigDir`). `NewManagerWithDir` exists for tests. There is no XDG or env override.
- **Shell integration:** `eval "$(ctx shell-hook)"` defines a `ctx()` wrapper function.
  - `ctx use X`: runs the real switch, which writes `state/current.env`, then `source`s that file.
  - `ctx deactivate`: `eval`s the output of `ctx deactivate --export`, which is `unset` lines only.
  - New shells source `current.env` if `CTX_CURRENT` is empty.
  - Fish parses `export K="V"` lines by hand.
- **Environment restoration:** none. Deactivation runs `unset` on a static list of about 60 vars, whatever their value was before. `current.env` is **global across shells**.
- **Prompts:** plain `bufio.Reader` y/N prompts. There is no prompt or TUI library and no TTY detection.
- **Output:** `fatih/color` (honours `NO_COLOR`), `tablewriter`. No command has `--json` today. Status and progress messages already go to stderr in `use`/`deactivate`.
- **Secrets:** OS keyring (`go-keyring`), falling back to 0600 files in `state/tokens`.
- **Tests:** stdlib `testing`, table-driven, `t.TempDir()` with `NewManagerWithDir`, `t.Setenv`. CI runs `go test -race ./...`, golangci-lint v2 and the e2e script.
- **Builds:** linux and darwin only (amd64, arm64), `CGO_ENABLED=0`.

## 2. Relevant existing abstractions to reuse

| Need | Reuse |
|------|-------|
| Command tree, flags, exit codes | cobra, `withExitCode`, `exitcode.go` |
| Paths | `config.Manager.ConfigDir()` / `StateDir()` (no new hardcoded `~/.config/ctx`) |
| Context schema, inheritance, validation | `ContextConfig`, `MergeFrom` (mergo), `ValidateContext`, `GetExtras`, `FormatContextDetails`, `printCurrentContext` |
| Activation pipeline | `switchContext()` failure collection plus `confirmContinueWithFailures` |
| Shell integration | the existing `ctx()` wrapper templates in `internal/shell/hook.go`. Extended, not duplicated |
| Browser profiles | `config.BrowserConfig`, `OpenURL` / `openURLChrome` / `openURLFirefox` |
| Colours, tables | `fatih/color`, `tablewriter` |
| TTY detection | `github.com/mattn/go-isatty`, already in `go.sum` as an indirect dep of `fatih/color`. Promoted to direct, so no new module |
| File locking | stdlib `syscall.Flock` (linux and darwin are the only targets) |

**No new third-party modules.**

## 3. Proposed architectural changes

The project has no provider interface to extend. Retrofitting one across AWS/GCP/k8s would be a large refactor with no benefit to this feature, so it is out of scope. Instead, a small, self-contained `internal/ai` package holds a provider interface for AI assistants only. The CLI, context activation and the shell hook depend on that interface, never on Claude specifics.

```
internal/ai/
  provider.go     Provider interface, Capabilities, AuthStatus, Installation, provider registry
  profile.go      Profile type, name/alias validation, path derivation, symlink-safe dir creation
  registry.go     profiles.yaml: versioned schema, flock, atomic write, corruption handling
  envpatch.go     EnvironmentPatch {Set, Unset}, Apply(environ) for child processes
  layers.go       per-shell activation state: layers (shell | context | default), snapshot of
                  original values (set vs unset vs empty), transition computation
  resolve.go      profile resolution precedence for `ctx ai run <provider>` without a profile
  statuscache.go  last-known auth status in state/ai/status.json (for cheap `list`)
internal/ai/claude/
  claude.go       Claude Code adapter: detect, login, logout, status, env patch, exec spec
internal/shell/
  hook.go         wrapper additions: ai sync after use/deactivate/logout/startup,
                  ai use/deactivate interception, shortcut (re)loading
  render.go       render an activation transition as bash/zsh or fish code with safe quoting
internal/cli/
  ai.go           `ctx ai` parent plus subcommands (ai_*.go split by concern)
internal/config/
  types_definitions.go   ContextConfig.AI field
  context.go             show/summary output for AI
```

### 3.1 Provider interface (concrete proposal)

```go
type Capabilities struct {
    BrowserLogin, APIKeyLogin, DeviceCodeLogin bool
    ConfigDirIsolation, NativeStatus, NativeLogout bool
    Interactive, NonInteractive, Identity, Usage   bool
}

type Provider interface {
    Name() string            // "claude"
    DisplayName() string     // "Claude Code"
    Binary() string          // "claude"; overridable for tests and custom installs
    Capabilities() Capabilities

    Detect(ctx context.Context) (Installation, error)                 // path, version, compatible?
    Environment(p Profile) (EnvironmentPatch, error)                  // isolation patch
    Login(ctx context.Context, p Profile, o LoginOptions) error       // attached to the TTY
    Logout(ctx context.Context, p Profile) error
    Status(ctx context.Context, p Profile) (AuthStatus, error)
}
```

- `Run` is **not** per provider. The core builds the argv and env from `Binary()` and `Environment()` and execs it. This keeps process semantics identical across providers.
- Unsupported operations return a typed `ErrUnsupported{Provider, Capability}`, rendered as `claude does not support <capability>`. They never return a silent success.
- Only `claude` is registered in V1. `ctx ai providers` also lists *known-but-unimplemented* names (codex, gemini, opencode, aider, copilot), detected with `exec.LookPath` only and shown as `not implemented`. Those names are rejected everywhere else.

## 4. New and modified packages and files

**New:** `internal/ai/*`, `internal/ai/claude/*`, `internal/shell/render.go`, `internal/cli/ai*.go`, tests next to each, `docs/features/ai.md`, `docs/design/ai-providers.md`, `examples/with-ai.yaml`.

**Modified (additive only):**
- `config/types_definitions.go`: `ContextConfig.AI`, plus `GetExtras` gains `"ai"`.
- `config/context.go`: AI section in `FormatContextDetails`.
- `config/config.go`: `ExpandConfigVars` reaches `AI` profile names. No change to `GenerateEnvVars`: AI vars do **not** go into the shared `current.env`.
- `cli/root.go`: register `ctx ai`, and add an AI section to `printCurrentContext`.
- `cli/use.go`: in `switchContext`, validate that referenced AI profiles exist (failures join the existing failure list), and print an AI line in `printSwitchSuccess`.
- `shell/hook.go`: wrapper additions (section 8).
- Docs: README, `docs/commands.md`, `docs/configuration/reference.md`, `docs/environment.md`, `mkdocs.yml` nav, CHANGELOG `[Unreleased]`.

Existing `ctx` behaviour does not change for anyone without an `ai:` block or AI profiles. The only change everyone receives is the wrapper's extra `ctx ai sync` call, which outputs nothing when there's no AI state (section 8.2).

## 5. Configuration schema

### 5.1 Profile registry: `<ConfigDir>/ai/profiles.yaml` (0600)

```yaml
version: 1
providers:
  claude:
    default: personal            # used by `ctx ai run claude` with no profile
    activate_default: false      # opt-in: apply default in shells (section 10)
    shortcut_pattern: "{provider}-{profile}"
    profiles:
      personal:
        description: Personal subscription
        auth_method: subscription
        alias: claude-personal
        email: me@example.com    # user-supplied, used for `--email` prefill; never "verified"
        created_at: 2026-11-30T12:00:00Z
        last_login_at: 2026-11-30T12:05:00Z
      legacy:
        description: My original ~/.claude
        auth_method: subscription
        external: true
        config_dir: /home/u/.claude   # only external profiles store a path
        alias: claude-legacy
```

- Managed profile directories are **derived** as `<ConfigDir>/ai/<provider>/<name>/` and never stored. Moving `ConfigDir` therefore keeps working.
- Unknown `version`: refuse with "registry was written by a newer ctx". Unknown fields: reads succeed, but writes are refused (strict decode check) so a newer ctx's data is never silently dropped.
- Corrupt YAML: every command fails with the file path and parse error. Nothing ever auto-resets or overwrites a corrupt registry.
- Writes: `flock(<ai>/profiles.lock)`, re-read, mutate, write temp (0600) in the same dir, `fsync`, `rename`. Readers don't lock (rename is atomic).
- No credentials are ever stored here. `credential_ref` is reserved for future API-key support (section 13).

### 5.2 Context schema

```yaml
ai:
  claude:
    profile: company
```

- Type: `AI map[string]*AIProviderRef` with `AIProviderRef{Profile string; Disabled bool}`. A map, so future providers need no struct change.
- Inheritance: mergo keeps child keys and fills missing keys from the parent, so a child overrides per provider. A child can opt out with `claude: {disabled: true}`.
- Validation (`ctx use`, `ctx show`): provider must be implemented, profile must exist in the registry, name must be valid. A missing profile is a switch *failure* that goes through the existing "continue anyway?" flow. It is never silently ignored.
- Several contexts reference the same profile, so credentials are never duplicated.

## 6. CLI command structure

All under `ctx ai`. `<provider>` is required wherever ambiguity is possible (names are unique per provider).

| Command | Behaviour |
|---------|-----------|
| `providers` | Table or `--json`: name, installed, version, support (`supported` / `not implemented`) |
| `doctor [provider]` | Binary found, version, `auth status` parses, `configDirectory` honoured (isolation check), registry readable, dir permissions, shell hook loaded, alias collisions, conflicting auth vars in the current env (names only) |
| `add <provider> [name]` | Interactive when name or flags are missing **and** stdin is a TTY. Flags: `--description`, `--auth subscription`, `--alias`, `--no-alias`, `--email`, `--no-login`. Creates dir 0700, then optional login |
| `import <provider> <name> --config-dir DIR --reference` | Registers an existing dir as `external`. No copy, no chmod, no writes into it |
| `list [provider] [--json]` | Registry plus **cached** status with `checked_at`. Never calls the provider. Shows `unknown` if never checked |
| `show <provider> <name> [--json]` | Metadata, derived path, external flag, referencing contexts, cached status |
| `login <provider> <name> [--email E] [--sso]` | Native browser login (section 7.2) |
| `logout <provider> <name>` | Native logout in the profile's env |
| `status [provider [name]] [--json]` | Live native status. Updates cache. Exit 0 always for multi-profile. For a single profile: 0 authenticated, 1 otherwise (mirrors `claude auth status`) |
| `use <provider> [name]` | Shell-local activation via the wrapper. With no name and a TTY: pick interactively |
| `deactivate <provider>` / `deactivate --all` | Drop the shell-local layer, then fall back to context/default/original (section 10) |
| `run <provider> [name] [--] [args...]` | Exec the provider with the profile env. Flag parsing stops after the positionals, so `--continue`, `-p` and so on pass through. One leading `--` is consumed |
| `select [provider]` | Interactive pick, then **run** (exec). The help text says to use `ctx ai use` to activate in the shell |
| `default <provider> <name>` / `--clear` | Sets the registry default. `--activate-in-shell` / `--no-activate-in-shell` toggles `activate_default` |
| `remove <provider> <name> [--yes] [--purge]` | Deregister. `--purge` also deletes a *managed* dir (section 9) |
| `shortcuts --shell S` (hidden) | Emits shortcut functions. Used by the hook |
| `sync --shell S` (hidden) | Emits the activation transition for the current shell. Used by the hook |

Non-interactive rule: prompts only appear when stdin **and** stderr are TTYs and a required value is missing. Otherwise the command fails with `missing --alias (non-interactive)`, never a hang. `--yes` is required for `remove` without a TTY.

Output rule: data goes to stdout (tables, JSON, shell code). Diagnostics, progress and hints go to stderr. JSON goes to stdout only and has no colour.

## 7. Authentication and credential isolation

### 7.1 Principles
- ctx never reads, copies, parses, refreshes or writes credential files or Keychain items. Claude Code owns the lifecycle. ctx's only touchpoints are `claude auth login|logout|status` run with the profile env.
- One profile is one `CLAUDE_CONFIG_DIR`. Isolation is the documented native mechanism.
- V1 supports `auth_method: subscription` only. `--console` is never passed, because Console keyless sign-ins are **not** isolated per dir (documented). That would break the core guarantee, and it also means API billing.

### 7.2 Login flow (`ctx ai login`, or `add` without `--no-login`)
1. `Detect`: binary present and compatible (section 7.5), otherwise an actionable error.
2. Require an interactive TTY. Otherwise fail with "login is interactive; run it in a terminal".
3. Build the env from the profile patch (section 7.3). That removes `CLAUDE_CODE_OAUTH_REFRESH_TOKEN`/`SCOPES`, so the login can't silently exchange some other account's token.
4. Headless detection (`SSH_CONNECTION` set, or no `DISPLAY`/`WAYLAND_DISPLAY` on Linux): set `CLAUDE_CODE_FULL_SIGN_IN_LINK=1` and print to stderr "open the printed URL in the browser signed in to <profile>". Older versions ignore the var.
5. Run `claude auth login --claudeai [--email E] [--sso]`, attached to the TTY. SIGINT reaches Claude via the foreground process group. ctx ignores SIGINT while waiting so it can report afterwards.
6. Non-zero exit or signal: "login cancelled or failed", state unchanged, exit 1.
7. **Verify:** run `status`. Report success only if `loggedIn && authMethod == "claude.ai"` and, when present, `configDirectory == profile dir`. Then record `last_login_at` and update the cache.
8. If the profile is already authenticated, `login` says so and asks before re-authenticating. `--force` skips the question.

### 7.3 Environment patch (Claude, subscription profile)

Applied to every Claude child process and to shell activation:

- **Set:** `CLAUDE_CONFIG_DIR=<profile dir>`, unless the profile is the native default (7.4).
- **Unset:** anything that the documented precedence ranks above subscription OAuth, would reroute the OAuth token, or would hijack login:
  `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_OAUTH_REFRESH_TOKEN`, `CLAUDE_CODE_OAUTH_SCOPES`, `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, `ANTHROPIC_WORKSPACE_ID`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS`.
  - `ANTHROPIC_BASE_URL` is unset because sending a subscription OAuth token to a third-party endpoint is a credential leak.
  - `ANTHROPIC_CUSTOM_HEADERS` is unset because headers can carry auth.
- **Untouched:** everything else, including `AWS_*` (ctx's own AWS context), proxies, and Claude's non-auth tuning vars.
- Per-profile override: `env:` (set) and `keep_env:` (names exempted from Unset, for example a corporate gateway). Both are explicit and visible in `show`.
- `apiKeyHelper` lives in `settings.json` inside the profile dir, so it's isolated by construction. If `status` reports an `authMethod` other than `claude.ai` for a subscription profile, `status`/`doctor` warn "profile expects subscription, Claude reports api_key_helper". It is not reported as plain "authenticated".
- Diagnostics print variable **names** only, never values.

### 7.4 Existing unmanaged config
- `~/.claude` is never touched by managed profiles.
- `import --reference` of a custom dir: the patch sets `CLAUDE_CONFIG_DIR=<dir>`.
- `import --reference` of the **native default** (`--config-dir ~/.claude`, or `--native-default`): the patch **unsets** `CLAUDE_CONFIG_DIR` instead of setting it. Native default layout (`~/.claude.json` outside the dir, Keychain key) is preserved, pending the 0.x verification. This also makes "run without any profile" expressible.
- External profiles: `remove` only deregisters. `--purge` is refused, with an error.

### 7.5 Version compatibility
No hardcoded minimum, because none is documented. `Detect` checks for compatibility by probing: `claude auth status --json` must exit 0 or 1 and return parseable JSON with `loggedIn`. Otherwise the error is "Claude Code <ver> lacks `claude auth status --json`; upgrade Claude Code". `configDirectory` is used as an isolation check when present, and skipped silently when absent (versions before 2.1.268).

### 7.6 Status values
`authenticated` (loggedIn, expected method), `unauthenticated` (exit 1, loggedIn false), `expired` (only if `loginExpiresAt` is present and in the past), `mismatch` (logged in with an unexpected method), `unknown` (never checked, cache only), `unsupported`, `error` (binary missing, bad JSON). We only report what the evidence supports. Identity (email) is shown only if the native JSON exposes it. The user-supplied `email` is labelled "expected email".

## 8. Shell integration

### 8.1 Per-shell state without leaking secrets
Restoring original values needs a snapshot. That snapshot may contain secrets, for example the `ANTHROPIC_API_KEY` we just hid from Claude. Design:

- Snapshot and layers live in a **non-exported** shell variable `__ctx_ai_state` (bash/zsh plain assignment, fish `set -g` without `-x`). Children, including Claude itself, never inherit it, and it is never written to disk.
- The wrapper passes it to ctx for one command only: `__CTX_AI_STATE="$__ctx_ai_state" command ctx ai sync ...`. Fish uses `env __CTX_AI_STATE=... ctx`. It is never passed in argv (visible in `ps`) and never in a file.
- Exported markers carry no secrets: `CTX_AI_CLAUDE=company`, `CTX_AI_CLAUDE_SOURCE=shell|context|default`. Used by `ctx ai status`, `ctx ai run claude` resolution and prompts.
- Snapshot encoding: base64 JSON `{var: {set: bool, value: string}}`. That distinguishes unset from empty.
- The snapshot is taken **once**, when the first AI layer activates. Later transitions (context A to context B, shell-use over context) reuse it, so managed values are never mistaken for originals.
- Child shells inherit the exported markers but not the snapshot. Deactivating there unsets the managed vars and prints "original values unavailable in a sub-shell". This is documented.

### 8.2 Hook changes (bash, zsh, fish; same `ctx()` wrapper, no new init mechanism)
- `ctx use X` (success): after `source current.env`, run `eval "$(…ctx ai sync --shell bash)"`.
- `ctx deactivate` / `ctx logout`: after the existing unset eval, run `ctx ai sync`. `CTX_CURRENT` is now empty, so the context layer is dropped and originals are restored.
- `ctx ai use …` / `ctx ai deactivate …`: eval their stdout (shell code). Prompts go to stderr/tty.
- `ctx ai add|import|remove|default` (success): re-eval `ctx ai shortcuts`.
- Shell startup: after the existing "source last context" step, run `ai sync` (picks up a context's AI profile and the opt-in default), then load shortcuts.
- `ai sync` prints nothing when no AI state applies, so non-AI users see no change.
- Rendering: bash/zsh values in single quotes with `'\''` escaping. Fish uses `string escape`-compatible quoting and `set -gx` / `set -e`. Variable names are validated against `^[A-Za-z_][A-Za-z0-9_]*$` before rendering. Fish doesn't reuse the fragile `export K="V"` parser: AI output is native fish code piped to `source`.
- Without the hook: `ctx ai use` explains how to load it and suggests `ctx ai run`. (An `eval "$(... --export)"` fallback was dropped: without the hook the saved original values are not passed back to ctx, so deactivating would unset them.)

### 8.3 Shortcuts
- Default name `{provider}-{profile}`, configurable per provider via `shortcut_pattern` and per profile via `alias`.
- Generated functions (bash/zsh): `claude-company() { command ctx ai run claude company -- "$@"; }`. Fish: `function claude-company; command ctx ai run claude company -- $argv; end`. Names and profiles are regex-validated, so no quoting games are possible.
- Collision safety:
  - `add` rejects aliases equal to an existing alias, the provider binary, `ctx`, or anything on `PATH` (override with `--force`).
  - At shell load time, a function is only defined if the name is not already a command/alias/builtin, or is a function ctx defined earlier. ctx tracks its own names in `__ctx_ai_shortcuts` and removes stale ones on refresh.
- Refresh happens automatically via the wrapper after add/remove. A shell without the wrapper is told: `eval "$(ctx shell-hook)"`. RC files are never edited.

## 9. Process execution (`ctx ai run`)

- Resolve the profile, build `env = Apply(os.Environ(), patch)`, look up the binary via `exec.LookPath`, then **`syscall.Exec`** (linux and darwin are the only targets).
- That gives the same PID: stdin, stdout, stderr, TTY and job control pass through untouched. Signals go straight to Claude, the exit code is Claude's own (including 128+n for signals), and no child process can be orphaned. No shell is involved and argv is passed as a slice.
- ctx prints nothing on success. Errors before exec go to stderr with ctx exit codes.
- No locks around execution. Concurrent runs of different profiles share nothing. Concurrent runs of the same profile rely on Claude's own locking (`.claude.json.lock` was observed).
- The parent shell is never modified (separate process). The exec'd env ignores any shell-active profile because the patch fully determines the auth vars.
- `ctx ai run` invoked from inside a Claude Code session inherits Claude's non-auth session vars (`CLAUDECODE`, …). ctx leaves unrelated vars alone. This is documented.

## 10. Precedence

For `claude` launched in a shell (what `CLAUDE_CONFIG_DIR` the shell holds):
1. `ctx ai run claude <name>` / shortcut: always the named profile, independent of shell state.
2. Shell-local `ctx ai use claude <name>`.
3. Active ctx context's `ai.claude.profile`.
4. Registry `default`, **only if** `activate_default: true` **and** the original snapshot had none of the auth vars from 7.3 or `CLAUDE_CONFIG_DIR` set.
5. Otherwise the user's untouched environment (unmanaged).

`ctx ai run claude` without a name resolves in the same order 2, 3, then the registry default, then an error listing profiles. It never silently uses the unmanaged config. When a context switch would apply a lower layer under an active shell layer, stderr says "Claude Code: keeping shell profile 'personal' (context wants 'company')".

## 11. Security considerations (threat model summary)

| Threat | Control |
|--------|---------|
| Path traversal and injection via names | Names and aliases match `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`. Reserved names: `default`, `none`, `all`. Paths are built with `filepath.Join` and checked to stay under `<ConfigDir>/ai/<provider>` |
| Symlink attacks | Leaf dir created with `os.Mkdir` (not `MkdirAll`) at 0700. `Lstat` must show a real dir owned by the user before use and before purge. Parents are created at 0700 and checked with `Lstat` |
| Accidental deletion | `--purge` is managed-only, needs confirmation or `--yes`, and lists the path. The tree is removed only after re-validating it with `Lstat`. Native `logout` runs first, best-effort, so the macOS Keychain item doesn't outlive the dir. External dirs are never deleted |
| Cross-account contamination | Fixed unset list (7.3). Refresh-token vars are removed before login. Status `configDirectory` check |
| Unexpected API billing | Subscription only. Auth-overriding vars stripped. `mismatch` status. `--console` never used |
| Secret leakage | No credentials in the registry. Snapshot is non-exported and never on disk. Diagnostics show var names only. JSON never contains env values. A redaction helper is covered by tests |
| Registry tampering / untrusted config | Strict decode, regex validation on load (a tampered name can't escape the root). External `config_dir` must be absolute and an existing directory. Registry is 0600 |
| Concurrent writes | `flock` plus atomic rename. Tests run parallel `add` calls |
| Shell injection via generated code | Only validated identifiers are rendered unquoted. Every value is single-quote escaped. Fuzz tests run the rendered output through real bash, zsh and fish where available |
| Browser misuse | ctx never intercepts or handles OAuth URLs or tokens. See 13 for the browser association limits |
| Policy | No rotation, no auto-switch on limits, no sharing, no private APIs. Profiles are only ever selected explicitly |

Config-dir isolation separates accounts for **one** OS user. It is not a boundary between mutually untrusted processes running as that user. This will be documented.

Pre-existing issue noticed (out of scope, reported only): `WriteEnvFileWithSecrets` writes `export K=%q` (Go quoting). When the file is sourced, `$`/backticks in values from context YAML are expanded by the shell.

## 12. Backward compatibility
- New `ai:` key and new files only. No migration. An absent registry means "no profiles".
- `GenerateEnvVars`, `current.env` and the static unset list are unchanged (`CLAUDE_CONFIG_DIR` is deliberately **not** added to it, so user-set values survive `ctx deactivate`).
- Old binaries reading a context with `ai:`: yaml.v3 non-strict decoding ignores the unknown key.
- The updated hook reaches users on their next shell start, because RC files already `eval` it.

## 13. Explicitly deferred (with reasons)
- **API-key auth:** the keyring infrastructure exists, but the key would have to live in the shell env for `ai use`, and native `--console` login is not dir-isolated. Recommendation: V1 is subscription only. Add `auth_method: api_key` + `credential_ref` (keyring) for `run` only in a follow-up.
- **Browser profile association:** Claude Code documents no browser selection, and ctx must not intercept OAuth URLs. V1 offers `--email` prefill plus headless full-link mode, with guidance to open the link in the right browser profile. Storing a `browser:` hint that ctx can't honour would be misleading, so it's left out.
- **Config sharing** (skills/agents/commands): documented as future work. No symlinks in V1.
- **Other providers:** the interface is ready. Each needs its own adapter, verified docs and tests.
- **Usage info:** no documented interface, so the `Usage` capability is false.

## 14. Testing strategy
- **Unit:** name/alias validation (including traversal and metacharacter corpus), registry round-trip/version/corruption/locking, path derivation, symlink rejection, patch generation, `Apply` (parent env untouched), layer transitions (shell over context, A to B, deactivate, default gating, unset vs empty), precedence, renderers, alias collision, status JSON parsing per version shape (fixtures: with and without `configDirectory`/`loginExpiresAt`), redaction, context inheritance/opt-out/validation.
- **Mock Claude:** a Go helper-process binary (built in `TestMain`, placed first on `PATH` as `claude`). It records argv, cwd, `CLAUDE_CONFIG_DIR`, the *presence* of the auth vars, signals received and the exit code to a JSON file. It emulates `auth login|status|logout` by keeping a marker file inside `CLAUDE_CONFIG_DIR`. No real accounts, no network.
- **Integration (build the `ctx` binary in `TestMain`):** covers the 16 scenarios in the spec. Two profiles, login both, concurrent run, separate dirs, an inherited `ANTHROPIC_API_KEY` stripped, exit code passthrough, SIGTERM delivery, clean `--json` stdout, remove/purge, external preserved.
- **Real-shell tests:** drive bash, zsh and fish (skipped if not installed) with `eval "$(ctx shell-hook)"` to cover `ai use`, deactivate restoring set/empty/unset originals, the context switch, and shortcuts. Extend `test/e2e/run_tests.sh` with an AI section using the mock.
- **Concurrency:** parallel `add`/`default`/`remove` on one registry, parallel `run` and `status`. Everything runs under `-race` (CI already does this).
- **Regression:** the full existing suite plus e2e, unchanged. `golangci-lint`, `go vet`, and `betteralign` on changed structs.
- **Manual acceptance** (two real subscriptions, documented in `docs/features/ai.md`): browser login A and B, identity as exposed, simultaneous interactive sessions, separate `/resume` history, persistence across terminal restart and reboot, logout isolation, `~/.claude` untouched (checksum before and after), plus the two open verifications in section 0. Results won't be reported as done until someone has actually run them.

## 15. Implementation phases
1. **Design** (this doc). Approval gate.
2. **Core:** `internal/ai` (profile, registry, patch, layers, resolve, status cache) plus unit tests.
3. **Claude adapter:** detect, login, logout, status, patch, import, plus mock binary and tests.
4. **CLI:** all `ctx ai` commands, prompts, JSON, doctor, shortcuts, `run` via exec.
5. **Context and shell:** `ai:` schema, validation, `ai sync`, hook changes for three shells, real-shell tests.
6. **Hardening:** security, concurrency and integration suites, race, lint, e2e.
7. **Docs and release readiness:** feature guide, reference, README, CHANGELOG `[Unreleased]`, final report. No commit, push or tag without approval.

## 16. Decisions requested
1. Subscription-only V1, API-key auth deferred (13)?
2. Browser association dropped from V1 in favour of `--email` prefill and full-link guidance (13)?
3. `syscall.Exec` for `run` (linux/darwin only, matching current release targets)?
4. Registry and managed dirs under `<ConfigDir>/ai/` (keeps everything in `~/.config/ctx`, like `state/cloud/*/gcloud` today) rather than an XDG data dir?
5. `ANTHROPIC_BASE_URL` / `ANTHROPIC_CUSTOM_HEADERS` stripped by default, with `keep_env` as the escape hatch?

## 17. Implementation notes (differences from the plan)

- The status cache lives in `<ConfigDir>/ai/status.json` (next to the registry, same lock and permission handling) rather than `state/ai/`.
- `ctx ai sync --shortcuts` emits both the activation transition and the shortcut functions, so a new shell makes one extra `ctx` call, not two. `ai sync` returns immediately when no registry, AI state or marker exists.
- The wrapper's `--help`/`-h` detection now matches whole arguments up to `--`. The old substring match treated profile and context names containing `-h` (for example `work-home`) as help requests.
- `claude auth login` gets the real stdout because it is an interactive terminal UI. `claude auth logout` output goes to stderr.
- `ctx ai add` without a terminal skips login instead of failing, and `ctx ai login` does not require a terminal itself: Claude Code decides how to handle a missing terminal.
- `ctx ai select` runs the chosen profile. Interactive shell activation is `ctx ai use <provider>` without a name, with prompts on stderr so the shell hook can still evaluate stdout.
- Tests: the cli and claude test binaries double as `ctx` and as a mock `claude` (dispatch on `argv[0]` in `TestMain`), so integration tests exercise real processes, real `exec` and the race detector without a separate build step.
- Account identity: real-account testing showed that `claude auth status --json` also reports `email`, `orgName` and `subscriptionType` when logged in. They are not documented, so they are parsed as optional display fields (status, show, login confirmation, expected-email warning) and never affect the authentication state.
