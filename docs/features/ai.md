# AI Assistant Profiles

Manage several accounts of an AI coding assistant, each fully isolated, and
choose the right one per shell, per context, or per command.

```bash
ctx ai add claude personal
ctx ai add claude company

ctx ai list
ctx ai status

claude-personal                 # shortcut: Claude Code with the personal account
claude-company                  # in another terminal, at the same time
```

**Supported providers:** Claude Code. Other assistants (Codex, Gemini CLI,
OpenCode, Aider, Copilot CLI) are recognised by `ctx ai providers` but are
**not implemented** and are rejected everywhere else.

## How it works

Each profile has its own Claude Code configuration directory, selected with
Claude Code's documented `CLAUDE_CONFIG_DIR` variable:

```
~/.config/ctx/ai/
├── profiles.yaml          # profile registry (no credentials)
├── status.json            # last known login status (for `ctx ai list`)
└── claude/
    ├── personal/          # CLAUDE_CONFIG_DIR for claude/personal
    └── company/           # CLAUDE_CONFIG_DIR for claude/company
```

Claude Code keeps everything for an account under that directory: its login
(`.credentials.json`, or on macOS a Keychain entry keyed to the directory),
settings, session history, project history, memory, global skills, custom
agents, MCP configuration and plugins. Two profiles can therefore run at the
same time without affecting each other.

ctx never reads, copies or refreshes credentials. Logging in, checking status
and logging out are done by Claude Code itself (`claude auth login|status|logout`)
running with the profile's directory.

Files in your project repository (for example `CLAUDE.md` or `.claude/` in the
repo) are shared by all profiles, as they would be without ctx.

## Concepts

| Action | Command | Effect |
|--------|---------|--------|
| Register a profile | `ctx ai add claude company` | Creates the registry entry and an empty, private (0700) configuration directory |
| Authenticate | `ctx ai login claude company` | Runs Claude Code's browser login for that directory |
| Run directly | `ctx ai run claude company [-- args]` | Starts Claude Code with the profile; the shell is not changed |
| Shortcut | `claude-company [args]` | Same as `ctx ai run claude company -- [args]` |
| Activate in a shell | `ctx ai use claude company` | Plain `claude` uses the profile in **this shell only** |
| Deactivate | `ctx ai deactivate claude` | Restores the shell's previous environment |
| Set a default | `ctx ai default claude personal` | Used by `ctx ai run claude` when no profile is named |
| Associate with a context | `ai: { claude: { profile: company } }` | `ctx use <context>` activates the profile in the shell |
| Log out | `ctx ai logout claude company` | Claude Code logs that profile out; other profiles are unaffected |
| Remove | `ctx ai remove claude company` | Removes the registration; the directory is **kept** |
| Purge | `ctx ai remove claude company --purge` | Logs out and **deletes** the directory (managed profiles only) |

## Setting up Claude Code

Requirements:

- Claude Code with the `claude auth` commands (check with `ctx ai doctor`).
  Version 2.1.268 or later is recommended: `claude auth status` then reports the
  configuration directory it used, which ctx verifies on every status check.
- A Claude subscription per account (Pro, Max, Team, Enterprise...).
- The ctx shell hook for `ctx ai use`, context activation and shortcuts:
  `eval "$(ctx shell-hook zsh)"` (see [Shell Integration](../commands.md#shell-integration)).

### Add a profile interactively

```text
$ ctx ai add claude
Profile name: company
Description: Company Claude subscription
Authentication: browser login (subscription)
Configuration:  fully isolated
Create shell shortcut? [Y/n]:
Shortcut name [claude-company]:
Account email (optional, pre-fills the login page): me@company.example
Authenticate now? [Y/n]:

Opening Claude Code authentication for profile claude/company...
Complete authentication in your browser, signed in to the account for 'company'.
If the browser does not open, press 'c' to copy the sign-in link.

✓ Authentication successful (claude/company, me@company.example (Company))

Provider:      Claude Code
Profile:       company
Configuration: /home/me/.config/ctx/ai/claude/company
Shortcut:      claude-company

Run:     ctx ai run claude company
         claude-company
```

"Authentication successful" is printed only after `claude auth status`
confirms a subscription (`claude.ai`) login in the profile's own directory.

### Add a profile non-interactively

Without a terminal, ctx never prompts: defaults are used and login is skipped.

```bash
ctx ai add claude company \
  --description "Company subscription" \
  --alias claude-company \
  --email me@company.example \
  --no-login

ctx ai login claude company      # later, in a terminal
```

| Flag | Description |
|------|-------------|
| `--description` | Free-text description |
| `--auth subscription` | Authentication method (only `subscription` is supported) |
| `--alias NAME` | Shortcut name (default `<provider>-<profile>`) |
| `--no-alias` | Do not create a shortcut |
| `--email` | Pre-fills the login page (`claude auth login --email`); stored as "expected email", never treated as verified |
| `--sso` | Log in with SSO |
| `--no-login` | Register only |

### Browser login and the right account

Claude Code opens your **default** browser. Claude Code does not document a
way to choose a browser for login, so ctx cannot send the login to a
particular browser profile. To sign in to the right account:

- use `--email` so the login page is pre-filled with the expected account, or
- press `c` when the browser opens, and paste the link into the browser
  profile that is signed in to that account.

On a machine without a display (SSH session, or Linux without `DISPLAY` /
`WAYLAND_DISPLAY`), ctx sets `CLAUDE_CODE_FULL_SIGN_IN_LINK=1` so Claude Code
(2.1.330 and later) prints the complete sign-in link for you to open
elsewhere. If the browser shows a code, paste it where Claude Code asks for it.

ctx does not intercept the login, read browser cookies or change your default
browser.

## Running profiles

### Direct execution: `ctx ai run`

```bash
ctx ai run claude company
ctx ai run claude personal --continue
ctx ai run claude company --model opus
ctx ai run claude company -p "Review this repository"
ctx ai run claude company -- -p "Review this repository" --output-format stream-json --verbose
```

- Everything after the profile goes to Claude Code unchanged. An optional `--`
  separates ctx's arguments from Claude's.
- ctx **replaces itself** with Claude Code (`exec`): same process ID,
  same stdin/stdout/stderr and terminal, signals (Ctrl-C, SIGTERM) go
  straight to Claude Code, and the exit code is Claude Code's own.
- ctx prints nothing on success, so machine-readable output
  (`--output-format json|stream-json`) is untouched. Errors before Claude Code
  starts go to stderr.
- The parent shell and the global Claude configuration are not modified.
- Profiles run concurrently without locks; the same profile can also run more
  than once, as Claude Code itself allows.
- Without a profile name, `ctx ai run claude` uses the profile active in this
  shell, then the active context's profile, then the default.

### Shortcuts

Every profile gets a shell function (unless `--no-alias`):

```bash
claude-company                     # = ctx ai run claude company
claude-company -p "Fix the tests"  # arguments are passed through
```

- The default name is `<provider>-<profile>`. Change it per profile with
  `--alias`, or per provider with `shortcut_pattern` in `profiles.yaml`
  (for example `ai-{profile}`).
- A shortcut is never defined over an existing command, alias, builtin or
  function; ctx prints a warning instead. `ctx ai add` also refuses aliases
  that exist in `PATH`.
- Shortcuts are refreshed automatically after `ctx ai add|import|remove|default`
  in shells with the ctx hook, and in every new shell. In a shell started
  before the hook was installed, run `eval "$(ctx shell-hook zsh)"` (or the
  bash/fish equivalent).

### Interactive selection: `ctx ai select`

```bash
ctx ai select           # pick any profile, then run it
ctx ai select claude    # pick a Claude Code profile
```

`select` **runs** the chosen profile, like `ctx ai run`. To choose a profile for
the current shell instead, use `ctx ai use claude` without a name.

## Shell activation: `ctx ai use`

```bash
ctx ai use claude company   # plain `claude` now uses company, in this shell
claude
ctx ai deactivate claude    # back to the previous environment
```

- Only the current shell changes; other terminals are not affected.
- The previous values of every variable ctx changes are remembered, including
  the difference between an unset and an empty variable, and are restored by
  `ctx ai deactivate`. Switching between profiles keeps the original values.
- The remembered values are kept in an **unexported** shell variable, so they
  are never visible to child processes (including Claude Code) and are never
  written to disk.
- A sub-shell started from an activated shell inherits the profile, but not
  the remembered values: deactivating there unsets the variables and says so.

Requires the ctx shell hook. Without it, `ctx ai use` explains how to load it
or how to apply the change with `eval "$(ctx ai use claude company --export)"`.

## Contexts

Select a profile in any context:

```yaml
# ~/.config/ctx/contexts/opsfabric-dev.yaml
name: opsfabric-dev
environment: development

aws:
  profile: opsfabric-dev
  region: eu-central-1

kubernetes:
  context: opsfabric-dev
  namespace: development

ai:
  claude:
    profile: company
```

```text
$ ctx use opsfabric-dev
✓ AWS profile: opsfabric-dev (eu-central-1)
✓ Kubernetes context: opsfabric-dev
✓ Claude Code: company

$ claude          # runs with the company profile
```

- Profiles are shared: any number of contexts can reference `company`
  without duplicating credentials.
- Inheritance works per provider: a child inherits its parent's `ai:` entries,
  overrides one with its own `profile`, or opts out with `disabled: true`:

  ```yaml
  extends: acme-base
  ai:
    claude:
      disabled: true
  ```

- `profile` supports `${VAR}` expansion from `env:` like other fields.
- `ctx use` reports a missing profile or an unimplemented provider as a failed
  step (and asks whether to continue), like other failed switches.
- Switching to another context swaps the profile; `ctx deactivate` and
  `ctx logout` restore the original environment.
- AI variables are applied per shell by the hook. They are **not** written to
  the shared `state/current.env`.

## Precedence

Which profile applies, from highest to lowest:

1. `ctx ai run claude <name>` and shortcuts: always the named profile,
   whatever the shell has active.
2. `ctx ai use claude <name>` in this shell. When it differs from the context's
   profile, ctx says so and keeps the shell's choice.
3. The active ctx context's `ai.claude.profile`.
4. The default profile, **only** with `ctx ai default claude <name> --activate-in-shell`,
   and only in shells that have no Claude configuration of their own (none of
   `CLAUDE_CONFIG_DIR`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`,
   `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_USE_*`, ... set).
5. Otherwise your environment is left as it is, and `claude` behaves exactly as
   without ctx.

`ctx ai deactivate claude` removes level 2; the context's profile (level 3)
then applies again if there is one.

## Environment isolation

For a subscription profile, ctx sets `CLAUDE_CONFIG_DIR` and **removes** these
variables from Claude Code's environment, because each of them would
otherwise override the subscription login, redirect requests (and the login
token) to another endpoint, or make `claude auth login` sign in to a different
account without the browser:

| Removed | Why |
|---------|-----|
| `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD` | Cloud provider routing outranks the subscription |
| `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY` | Outrank the subscription (API billing) |
| `CLAUDE_CODE_OAUTH_TOKEN` | A token for another account |
| `CLAUDE_CODE_OAUTH_REFRESH_TOKEN`, `CLAUDE_CODE_OAUTH_SCOPES` | Make `claude auth login` skip the browser |
| `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, `ANTHROPIC_WORKSPACE_ID` | Other credential sources |
| `ANTHROPIC_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS` | Would send requests, and the subscription token, elsewhere |

Nothing else is changed: `PATH`, `AWS_*` from your ctx context, proxies and
all other variables pass through.

In `ctx ai run`, this applies only to the Claude Code process. With
`ctx ai use` and contexts, it applies to the shell until deactivation, which
restores every removed variable.

If you deliberately use a gateway, keep its variables per profile in
`profiles.yaml`:

```yaml
providers:
  claude:
    profiles:
      company:
        auth_method: subscription
        keep_env: [ANTHROPIC_BASE_URL]           # pass through from the environment
        env:
          ANTHROPIC_CUSTOM_HEADERS: "X-Team: platform"   # or set explicitly
```

`ctx ai doctor` lists which of these variables are set in your environment
(names only, never values).

## Existing Claude Code configuration

Your existing `~/.claude` is never moved, modified or deleted. Plain `claude`
outside ctx keeps working as before.

To manage it as a profile, register it in place:

```bash
ctx ai import claude personal --config-dir ~/.claude --reference
```

- Nothing is copied. The profile is marked **external**.
- For the default location `~/.claude`, ctx runs Claude Code with
  `CLAUDE_CONFIG_DIR` **unset**, exactly as Claude Code runs without ctx
  (its default layout also uses `~/.claude.json` outside that directory).
- `ctx ai remove` only removes the registration; `--purge` is refused.
- `ctx ai logout` on an external profile asks for confirmation (or `--yes`),
  because it logs out the configuration Claude Code also uses outside ctx.
- Other directories (for example an existing `~/.claude-work`) can be imported
  the same way; ctx then sets `CLAUDE_CONFIG_DIR` to that directory.

## Status and automation

```text
$ ctx ai list
   PROVIDER  PROFILE             AUTH          STATUS                              ALIAS
*  claude    company             subscription  authenticated (checked 2h ago)      claude-company
   claude    personal (default)  subscription  authenticated (checked 2h ago)      claude-personal
   claude    consulting          subscription  unauthenticated (checked just now)  claude-consulting

Status is the last known result; run 'ctx ai status' to check now. * = active in this shell
```

`ctx ai list` never contacts Claude Code; it shows the last known status and
when it was checked (`unknown (not checked)` if never). `ctx ai status` asks
Claude Code now, and shows which account each profile is signed in to:

```text
$ ctx ai status
   PROVIDER  PROFILE   STATUS           ACCOUNT               ORG       PLAN  DETAIL
   claude    company   authenticated    me@company.example    Company   team  sign-in ends 2026-12-29
   claude    personal  authenticated    me@personal.example   Personal  max   sign-in ends 2026-12-11
```

`ctx ai show` repeats the account from the last check. After `ctx ai login`,
the success message names the signed-in account, and if the profile has an
expected email (`--email`) that differs, ctx warns that you may have signed
in to the wrong account.

| Status | Meaning |
|--------|---------|
| `authenticated` | Logged in with a Claude subscription |
| `unauthenticated` | Not logged in |
| `expired` | Claude Code reports a sign-in end time in the past (Claude Code 2.1.318+) |
| `mismatch` | Logged in, but not with a subscription (for example an API key or `apiKeyHelper` in the profile's settings) |
| `unknown` | Never checked (`list` only) |
| `unsupported` | The installed Claude Code has no usable `claude auth status --json` |
| `error` | Claude Code missing, failed, or used another directory than the profile's |

JSON output for scripts and agent harnesses (never contains credentials or
environment values):

```bash
ctx ai list --json
ctx ai status --json
ctx ai status claude company      # exit 0 if authenticated, 1 otherwise
ctx ai show claude company --json
ctx ai providers --json
```

```json
{
  "profiles": [
    {
      "checked_at": "2026-11-30T21:34:44Z",
      "provider": "claude",
      "name": "company",
      "auth_status": "authenticated",
      "provider_auth_method": "claude.ai",
      "email": "me@company.example",
      "org_name": "Company",
      "subscription_type": "team",
      "active": false
    }
  ]
}
```

Example: review the current diff with a specific account from a script or CI
job (the account must have been logged in on that machine):

```bash
ctx ai status claude company >/dev/null || { echo "claude/company is not logged in" >&2; exit 1; }
git diff | ctx ai run claude company -- -p "Review this diff" --output-format json > review.json
```

## Command reference

| Command | Description |
|---------|-------------|
| `ctx ai providers [--json]` | Providers, whether installed, version, support |
| `ctx ai doctor [provider]` | Installation, isolation check, registry, directories, shortcuts, conflicting variables |
| `ctx ai add [provider] [name] [flags]` | Register a profile (interactive in a terminal; provider defaults to `claude`) |
| `ctx ai import <provider> <name> --config-dir DIR --reference` | Register an existing directory in place |
| `ctx ai list [provider] [--json]` | Profiles with last known status |
| `ctx ai show [provider [name]] [--json]` | Profile details and contexts using it |
| `ctx ai login [provider [name]] [--email E] [--sso] [--force]` | Native browser login, verified |
| `ctx ai logout [provider [name]] [--yes]` | Native logout of that profile only |
| `ctx ai status [provider [name]] [--json]` | Check login status now |
| `ctx ai use <provider> [name]` | Activate in the current shell (interactive without a name) |
| `ctx ai deactivate <provider>` / `--all` | Undo `ctx ai use` in the current shell |
| `ctx ai run <provider> [name] [--] [args]` | Run with a profile without changing the shell |
| `ctx ai select [provider] [-- args]` | Pick a profile interactively and run it |
| `ctx ai default <provider> [name]` | Show/set the default (`--clear`, `--activate-in-shell`, `--no-activate-in-shell`) |
| `ctx ai remove [provider [name]] [--yes] [--purge]` | Remove a registration; `--purge` also deletes a managed directory |

Commands that act on one profile (`show`, `login`, `logout`, `remove`, `use`)
let you pick it from a list when you leave out the provider or name in a
terminal; with a single matching profile it is used directly. Without a
terminal they never prompt: the error names the command to run and lists the
registered profiles.

## Profile registry

`~/.config/ctx/ai/profiles.yaml` (mode 0600) is written by the commands above;
editing it by hand is supported:

```yaml
version: 1
providers:
  claude:
    default: personal
    activate_default: false
    shortcut_pattern: "{provider}-{profile}"
    profiles:
      personal:
        description: Personal subscription
        auth_method: subscription
        alias: claude-personal
        created_at: 2026-11-30T12:00:00Z
        last_login_at: 2026-11-30T12:05:00Z
      company:
        description: Company subscription
        auth_method: subscription
        alias: claude-company
        email: me@company.example     # pre-fills login; not verified
      legacy:
        auth_method: subscription
        external: true
        config_dir: /home/me/.claude
        native_default: true
```

- Managed profile directories are derived (`<config dir>/ai/<provider>/<name>`)
  and not stored.
- Profile and shortcut names: letters, digits, `-` and `_`, starting with a
  letter or digit, at most 63 characters. `default`, `none` and `all` are reserved.
- Every load validates names, shortcuts, paths and variable names, so a
  hand-edited or tampered file cannot point ctx outside its directory or
  inject shell code.
- Writes are atomic and serialised by a lock, so concurrent ctx commands are safe.
- A corrupted file is reported with its path and is never overwritten.
  A file written by a newer ctx (newer `version`, or unknown fields) is
  read but never rewritten.

## Security

- **Credentials** stay under Claude Code's control in the profile directory
  (or macOS Keychain). ctx stores no tokens or keys, and never prints
  environment values in diagnostics or JSON.
- **Directories** are created with mode 0700, files with 0600. ctx refuses to
  use or delete a profile directory that is a symbolic link or owned by
  another user.
- **Deletion** happens only with `remove --purge`, after confirmation, only for
  directories ctx created, and only after logging the profile out (so no
  Keychain entry outlives its directory).
- **Shell code** generated by ctx quotes every value and only emits validated
  names; arguments to `ctx ai run` are passed to Claude Code directly, never
  through a shell.
- **Billing:** subscription profiles strip API-key variables, and a profile
  that ends up logged in another way is reported as `mismatch`, not
  `authenticated`.
- **Scope:** configuration directories separate accounts for one OS user. They
  are not a security boundary between untrusted programs running as that user.
- Profiles are always chosen explicitly. ctx does not rotate accounts, switch
  accounts when usage limits are reached, or share subscriptions.

## Troubleshooting

| Symptom | Fix |
|---------|-----|
| `ctx ai use` says the shell hook is not loaded | Add `eval "$(ctx shell-hook zsh)"` (or bash/fish) to your rc file and open a new shell |
| Shortcut not found | Open a new shell, or `eval "$(ctx shell-hook zsh)"`. If ctx printed "name is already in use", choose another `--alias` |
| `claude` still uses the old account | Check `echo $CLAUDE_CONFIG_DIR $CTX_AI_CLAUDE`; a shell-local `ctx ai use` wins over the context (see [Precedence](#precedence)) |
| Status `mismatch` | The profile uses an API key or `apiKeyHelper` instead of the subscription. Remove `apiKeyHelper` from the profile's `settings.json` if set, then `ctx ai login claude <name> --force` |
| Status `error: isolation check failed` | Claude Code used a different directory than the profile's; update Claude Code and report the issue |
| Status `unsupported` | Update Claude Code (needs `claude auth status --json`) |
| Logged in to the wrong account | `ctx ai logout claude <name>`, then `ctx ai login claude <name> --email <right email>`, or copy the link (`c`) into the right browser profile |
| Login on a remote machine | ctx detects SSH sessions and asks Claude Code for the full sign-in link; open it on any machine |
| Anything else | `ctx ai doctor` |

## Known limitations

- Only Claude Code is implemented.
- Only subscription (browser) login. API-key profiles are not supported:
  Claude Console sign-ins are not kept apart by configuration directory, and
  ctx does not store API keys.
- No browser-profile selection for login (not offered by Claude Code); use
  `--email` or copy the link.
- Account identity (email, organization, plan) comes from fields of
  `claude auth status --json` that Claude Code reports but does not document.
  It is shown when present and simply omitted if a Claude Code version stops
  reporting it; login status never depends on it.
- Configuration (skills, agents, settings) is not shared between profiles.
  Each profile starts empty; sharing may be added later.
- Fish support is generated and syntax-checked, but its runtime behaviour is
  less tested than bash and zsh.

## Manual acceptance test (two real accounts)

Automated tests use a mock Claude Code. Before relying on ctx for real
accounts, verify with two subscriptions you own (A and B):

1. `sha256sum ~/.claude/.credentials.json ~/.claude.json 2>/dev/null; ls -la ~/.claude` and keep the output (on macOS, skip the credentials file; it is in the Keychain).
2. `ctx ai add claude a` and log in with account A in the browser; `ctx ai status claude a` shows `authenticated`.
3. `ctx ai add claude b` and log in with account B; check you were on B's account page.
4. In each profile run `/status` inside Claude Code (`claude-a`, then `claude-b`) and confirm the account shown is A, respectively B.
5. Run `claude-a` and `claude-b` in two terminals at the same time; both work.
6. Have a short conversation in each; `/resume` in A does not list B's session and vice versa.
7. Close all terminals (and, once, reboot); `ctx ai status` still shows both authenticated.
8. `ctx ai logout claude a`; `ctx ai status` shows A unauthenticated and B still authenticated.
9. Repeat step 1 and compare: the existing `~/.claude` is unchanged; plain `claude` still uses your original account.
10. `ctx ai import claude original --config-dir ~/.claude --reference`; `ctx ai status claude original` shows the original account's status; `claude-original` behaves like plain `claude`.
11. `ctx ai remove claude a --purge`; the directory is gone and B still works.
