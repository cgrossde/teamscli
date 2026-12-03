# daemon

Manage a launchd agent that silently refreshes your Microsoft Teams access token
every 45 minutes. Because access tokens expire after 1 hour, refreshing at 45
minutes maintains a 15-minute buffer. The Graph refresh token itself (~90-day
lifetime) is renewed on successful refresh calls.

One agent is installed per credential profile. The agent runs
`teamscli auth refresh --profile <profile>` on a timer and writes output to a
per-profile log file. Plane A uses a fixed 24-hour SPA refresh token, so the
daemon also launches headless Chrome when that session is missing or at least
12 hours old. Normal runs remain silent; renewal prints one progress line.

`teamscli auth login` suggests running `teamscli auth daemon start` after a successful
first login.

## Usage

```
teamscli auth daemon <subcommand> [--profile <profile>]
```

| Subcommand | Description |
|---|---|
| `start` | Install the launchd plist and load the agent |
| `stop` | Unload the agent and remove the plist |
| `status` | Show install state, running state, PID, paths |
| `logs` | Tail the refresh log |

## Subcommands

### daemon start

```
teamscli auth daemon start [--profile <profile>]
```

Writes a launchd plist to `~/Library/LaunchAgents/de.chris-labs.teamscli.<profile>.plist`
and loads it with `launchctl load`. If a plist for this profile already exists it
is replaced and reloaded.

The agent is started immediately (`RunAtLoad true`) and then re-runs every 2700
seconds (45 minutes) via `StartInterval`. Because launchd `StartInterval` is used
(not `StartCalendarInterval`), the agent **persists across reboots** — launchd
re-registers it automatically when the user logs in.

The absolute path to the `teamscli` binary is found at install time via `$PATH`
(falling back to the running executable), but symlinks are deliberately not
resolved. A stable Homebrew shim such as `/opt/homebrew/bin/teamscli` therefore
survives cask upgrades.

### daemon stop

```
teamscli auth daemon stop [--profile <profile>]
```

Unloads the agent with `launchctl unload` and deletes the plist file. The log
file is preserved.

### daemon status

```
teamscli auth daemon status [--profile <profile>]
```

Prints profile, state, refresh interval, plist path, and log path. State is one
of `running (pid N)`, `loaded`, `last run failed (exit N)`,
`not loaded by launchd`, or `broken — binary not found: <path>`. A stop-and-start
recovery command is shown only when reinstalling helps: a missing binary, an
agent launchd has not loaded, or exit 78 (launchd could not start the program).
Other non-zero exits are ordinary refresh failures, such as being offline; check
the log.

### daemon logs

```
teamscli auth daemon logs [--profile <profile>] [-f] [-n <N>]
```

Shows the last N lines of the refresh log. With `-f` / `--follow`, streams new
lines as they arrive (equivalent to `tail -f`).

## Flags

All subcommands accept `--profile`. When omitted the default profile is used
(see `teamscli auth default`).

### daemon logs flags

| Flag | Short | Default | Description |
|---|---|---|---|
| `--follow` | `-f` | false | Stream new log lines as they arrive |
| `--lines` | `-n` | 20 | Number of lines to show |

## Paths

| Resource | Path |
|---|---|
| Plist | `~/Library/LaunchAgents/de.chris-labs.teamscli.<profile>.plist` |
| Log file | `~/Library/Logs/teamscli/<profile>-refresh.log` |
| launchd label | `de.chris-labs.teamscli.<profile>` |

Both stdout and stderr from `teamscli auth refresh` are written to the same log
file.

## Plist structure

The generated plist uses `StartInterval` (not `RunAtLoad`-only), which means:

- **Runs once immediately** when loaded (`RunAtLoad true`).
- **Repeats every 2700 s** (45 min) indefinitely (`StartInterval 2700`).
- **Survives reboots**: launchd re-loads all `~/Library/LaunchAgents` plists at
  user login; no `KeepAlive` or `LaunchOnlyOnce` flags are set. The timer
  restarts from zero after each login.

The plist does **not** set `KeepAlive` or `ThrottleInterval`, so a failed
refresh is not retried until the next 45-minute tick.

The `PATH` environment variable is captured from the installing shell and
embedded in the plist so that `teamscli` resolves correctly even when launchd's
default environment differs. `TEAMSCLI_CERT_ISSUER` (see `docs/auth.md`) is
embedded too when set, so headless renewal auto-selects the same client
certificate. Rerun `teamscli auth daemon start` after changing either.

## Output format

### daemon status

```
profile:  default
state:    running (pid 8341)
interval: every 45 min
plist:    /Users/alice/Library/LaunchAgents/de.chris-labs.teamscli.default.plist
logs:     /Users/alice/Library/Logs/teamscli/default-refresh.log
→ teamscli auth daemon logs --profile default
```

When the recorded binary disappeared:

```
profile:  default
state:    broken — binary not found: /opt/homebrew/bin/teamscli
interval: every 45 min
plist:    /Users/alice/Library/LaunchAgents/de.chris-labs.teamscli.default.plist
logs:     /Users/alice/Library/Logs/teamscli/default-refresh.log
→ teamscli auth daemon stop --profile default && teamscli auth daemon start --profile default
→ teamscli auth daemon logs --profile default
```

When the daemon is not installed:

```
daemon not installed for profile "default"
→ teamscli auth daemon start --profile default
```

### daemon logs

Each refresh attempt writes a single timestamped line (or a short error trace if
the refresh fails). Example output:

```
2026-05-21T09:00:03Z token refreshed ok (profile: default, expires: 2026-05-21T10:00:03Z)
2026-05-21T09:45:03Z token refreshed ok (profile: default, expires: 2026-05-21T10:45:03Z)
2026-05-21T10:30:03Z token refreshed ok (profile: default, expires: 2026-05-21T11:30:03Z)
```

## Examples

Install the daemon for the default profile and confirm it is running:

```
$ teamscli auth daemon start
daemon started for profile "default" (refreshes every 45 min)
→ teamscli auth daemon status --profile default

$ teamscli auth daemon status
profile:  default
state:    running (pid 8341)
interval: every 45 min
plist:    /Users/alice/Library/LaunchAgents/de.chris-labs.teamscli.default.plist
logs:     /Users/alice/Library/Logs/teamscli/default-refresh.log
→ teamscli auth daemon logs --profile default
```

Install a second agent for a non-default profile:

```
$ teamscli auth daemon start --profile corp
daemon started for profile "corp" (refreshes every 45 min)
→ teamscli auth daemon status --profile corp
```

Follow live refresh output:

```
$ teamscli auth daemon logs --follow
2026-05-21T10:30:03Z token refreshed ok (profile: default, expires: 2026-05-21T11:30:03Z)
```

Show the last 50 lines without following:

```
$ teamscli auth daemon logs -n 50
```

Stop the daemon:

```
$ teamscli auth daemon stop
daemon stopped and removed for profile "default"
```

## Implementation

| File | Role |
|---|---|
| `cmd/daemon.go` | Cobra subcommands (`start`, `stop`, `status`, `logs`); flag parsing; calls into `internal/daemon` |
| `internal/daemon/daemon.go` | Core logic: plist template, `Install`, `Remove`, `GetStatus`, `FormatStatus`, `Label`, `PlistPath`, `LogPath` |

`daemon logs` delegates directly to `tail(1)` — it does not buffer or reformat
the log content.
