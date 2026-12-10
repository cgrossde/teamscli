# auth

Manage Microsoft Teams authentication profiles. Each profile stores a delegated-auth credential (access token + refresh token) in the macOS Keychain under the service name `teamscli`.

**First time?** Run `teamscli setup` — it authenticates and optionally installs the Claude skill in one step.

**Token lifetimes:**
- Graph access token: ~1 hour
- Graph refresh token: ~90 days (renewed on every refresh call)
- Plane A refresh token: fixed 24 hours from its authorization-code exchange
  because the Teams web redirect is registered as an SPA; rotation does not
  extend that deadline
- Plane A access tokens (ic3, chatsvcagg, spaces, presence): ~1 hour each; derived on-demand, cached in-memory only

All commands except `auth login` and `auth reauth` resolve the profile via `--profile`, falling back to the stored default, then to the single saved profile when unambiguous.

---

## OAuth configuration and opt-in scopes

The compiled-in defaults use the Microsoft Graph PowerShell public client in
the `common` tenant with the scopes needed for chat, mail, and calendar. They
do **not** include the meeting transcript scopes.

| Environment variable | Purpose |
|---|---|
| `TEAMSCLI_CLIENT_ID` | OAuth public-client application (client) ID |
| `TEAMSCLI_TENANT_ID` | Tenant ID, or `common` |
| `TEAMSCLI_SCOPES` | Complete space-separated scope list; **replaces** the defaults |

The resolved client ID, tenant, and scope list are stored in the profile's
Keychain entry at login. Later refreshes use the stored values, so
`teamscli auth refresh` and the background launchd daemon do not need the
`TEAMSCLI_*` variables in their environment. Profiles created by an older
teamscli have no stored OAuth configuration and use the compiled-in defaults;
re-run `teamscli auth login` with the variables set to persist custom values.

`auth login` and `auth reauth` on an existing profile start from its stored
values; each `TEAMSCLI_*` variable that is set overrides only its own field.
Re-logging in from a shell without the variables therefore keeps the profile's
client, tenant, and scopes. To return a profile to the defaults, run
`teamscli auth logout` first.

### Meeting transcript access

Graph transcript commands need two delegated permissions:

- `OnlineMeetings.Read` — resolve a Teams join URL to an online meeting
- `OnlineMeetingTranscript.Read.All` — list and download transcripts

Both must be present on the app registration with admin consent. Then set the
full scope list and re-authenticate:

```sh
export TEAMSCLI_CLIENT_ID='<app-id>'
export TEAMSCLI_TENANT_ID='<tenant-id>'
export TEAMSCLI_SCOPES='Mail.Read Mail.ReadWrite Chat.ReadWrite Calendars.Read User.Read User.ReadBasic.All ChatMessage.Send ChannelMessage.Send Team.ReadBasic.All Channel.ReadBasic.All OnlineMeetings.Read OnlineMeetingTranscript.Read.All offline_access'

teamscli auth logout --profile work
teamscli auth login  --profile work
```

Changing `TEAMSCLI_SCOPES` requires logout + login; a cached access token
keeps its original scopes for up to an hour, and `auth refresh` alone may not
trigger the consent round-trip.

The app registration must allow `http://localhost:3199` as a public-client
redirect URI — that port is hardcoded by the PKCE callback server.

**Users without admin consent** omit the two transcript scopes from
`TEAMSCLI_SCOPES`. Login succeeds, and `teamscli meetings transcript` selects
the browser fallback automatically (see [meetings.md](meetings.md)). If
`auth login` fails with `consent_required` or `AADSTS65001`, the app or tenant
does not grant the scopes; remove them and use the fallback.

> The M365 CLI requests `{resource}/.default`, which returns every delegated
> permission already consented on the app. teamscli requests only the scopes
> named in `TEAMSCLI_SCOPES`, so the same app ID can work with `m365` while
> teamscli still needs the explicit transcript scopes added.

---

## auth login

Authenticate via PKCE and save a new profile to the Keychain.

### Usage

```
teamscli auth login [--profile <name>]
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | `default` (or resolved default) | Profile name to store credentials under |

### Process

1. Binds a local HTTP server on `127.0.0.1:3199`. Port 3199 is hardcoded — the app registration (`14d82eec-204b-4c2f-b7e8-296a70dab67e`) only permits this specific redirect URI. If another `teamscli auth login` is already in progress the bind fails immediately with a descriptive error.
2. Launches Chrome with `--remote-debugging-port=9223`. When `TEAMSCLI_CERT_ISSUER` holds the issuer CN of your corporate SSO client certificate (e.g. `Contoso Engineering SSO CA G2`), Chrome auto-selects that certificate (`--auto-select-certificate-for-urls` for the `login.microsoftonline.com`, `login.microsoft.com`, and `certauth.login.microsoftonline.com` hosts); unset, Chrome may show its certificate picker. The headless renewal and transcript/SharePoint sessions use the same setting. Uses a dedicated Chrome profile directory at `~/.config/teamscli/chrome-profile` so it does not interfere with the user's normal Chrome session. Port 9223 must be free — it is what the Plane A CDP flow (step 5a) connects to.
3. Chrome binary search order (first match wins):
   - `CHROME_APP` environment variable (path to the `.app` bundle or binary)
   - `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome`
   - `/Applications/Chromium.app/Contents/MacOS/Chromium`
   - `/Applications/Brave Browser.app/Contents/MacOS/Brave Browser`
   - `/usr/bin/google-chrome`, `/usr/bin/google-chrome-stable`
   - `/usr/bin/chromium-browser`, `/usr/bin/chromium`
   - Fallback: system `open` (no kill handle; user closes browser manually)
4. Waits up to 120 seconds for the OAuth callback. On timeout, terminates Chrome and exits non-zero.
5. Exchanges the authorization code for tokens, calls `/me` to retrieve the `userPrincipalName`, and saves the entry to the Keychain.
5a. **Plane A PKCE flow** — attaches to the already-open Chrome window via CDP on port 9223, opens a new tab, and navigates it to the AAD authorize URL for `client_id=5e3ce6c0-2b1f-4285-8d4b-75ee78787346` (Teams web app). The SSO session from step 4 is still live, so AAD redirects silently with `prompt=none` — no second user interaction. The auth code is read from `location.hash` and exchanged for a Plane A refresh token. The token and its acquisition time are saved alongside the Graph token in the Keychain. On failure (e.g. conditional access), a warning is printed but exit code remains 0 — Graph login already succeeded. Retry with `auth reauth`.
6. Chrome is closed. When stdout is a terminal and the background refresh daemon is not already installed, prompts: `Start background token-refresh daemon? [Y/n]`. Answering `Y` or pressing Enter installs a launchd agent (`de.chris-labs.teamscli.<profile>`) that runs `teamscli auth refresh --profile <profile>` every 45 minutes. Answer `n` to skip — the daemon can be installed later with `teamscli auth daemon start`.

### Output

```
logged in as alice.smith@contoso.com (profile: work) (Plane A: acquired)
[exit:0 | 6700ms]
```

If Plane A fails:
```
Acquiring Plane A token (Teams internal API)...
warning: Plane A auth failed: <reason>
Run `teamscli auth reauth --profile work` to retry.
logged in as alice.smith@contoso.com (profile: work) (Plane A: failed — run auth reauth)
[exit:0 | 5200ms]
```

If the daemon prompt is shown and accepted:
```
logged in as alice.smith@contoso.com (profile: work) (Plane A: acquired)
[exit:0 | 6700ms]
daemon started (refreshes every 45 min) — teamscli auth daemon status
```

### Examples

```sh
# First-time login, implicit "default" profile
teamscli auth login

# Named profile for a second account
teamscli auth login --profile personal

# Override Chrome binary (e.g. Canary)
CHROME_APP="/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary" \
  teamscli auth login --profile work

# Auto-select the corporate SSO client certificate (put the export in your shell profile)
export TEAMSCLI_CERT_ISSUER="Contoso Engineering SSO CA G2"
teamscli auth login --profile work
```

---

## auth reauth

Delete the existing credential for a profile and run the full PKCE login flow again. Use when the refresh token has expired (~90 days) or after a password change.

### Usage

```
teamscli auth reauth [--profile <name>]
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | resolved default | Profile to re-authenticate |

### Process

1. Deletes the existing Keychain entry for the profile (non-fatal if not found).
2. Runs the identical PKCE flow as `auth login` — same port, same Chrome launch, same daemon prompt.

### Output

```
logged in as alice.smith@contoso.com (profile: work) (Plane A: acquired)
[exit:0 | 2891ms]
```

If Plane A fails during reauth:
```
Acquiring Plane A token (Teams internal API)...
warning: Plane A auth failed: <reason>
Run `teamscli auth reauth --profile work` to retry.
logged in as alice.smith@contoso.com (profile: work) (Plane A: failed — run auth reauth)
[exit:0 | 5200ms]
```

### Examples

```sh
teamscli auth reauth
teamscli auth reauth --profile personal
```

---

## auth status

Show stored profiles with account, token expiry, and save time.

### Usage

```
teamscli auth status [--profile <name>]
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | (all profiles) | Limit output to one named profile |

### Output

Without `--profile`, prints one block per saved profile separated by blank lines. With `--profile`, prints the single matching block.

Each block:
```
profile: work
account: alice.smith@contoso.com
expires: 2026-05-21 14:30 (in 47m)
saved:   2026-05-21 13:43
plane-a: acquired 6h ago, renews at 12h
```

When Plane A has not yet been acquired (pre-Phase-1 profile or failed `auth reauth`):
```
profile: work
account: alice.smith@contoso.com
expires: 2026-05-21 14:30 (in 47m)
saved:   2026-05-21 13:43
plane-a: not yet acquired (unlocks org chart, title, department) — run: teamscli auth reauth --profile work
```

When headless renewal reached an AAD redirect requiring user interaction:
```
plane-a: needs interactive login — run: teamscli auth reauth --profile work
```

Foreground commands honor this flag and do not repeatedly launch Chrome. The
daemon ignores it and retries while the token is aging or missing. A successful
headless renewal or `auth reauth` clears it after the Keychain save succeeds.
With no working daemon, `auth reauth` is the only recovery path.

Expiry hint:
- `(expired)` — access token past expiry (auto-refresh still possible while refresh token is valid)
- `(in Nm)` — less than 1 hour remaining
- `(in Nh)` — 1 hour or more remaining

Corrupt entries (Keychain item unreadable) are shown as:
```
profile: work
  (corrupt — run: teamscli auth login --profile work)
```

No profiles:
```
no saved profiles — run: teamscli auth login
[exit:0 | 4ms]
```

### Examples

```sh
teamscli auth status
teamscli auth status --profile work
```

---

## auth logout

Remove the Keychain entry for a profile.

### Usage

```
teamscli auth logout [--profile <name>]
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | resolved default | Profile to remove |

### Output

```
logged out: work
[exit:0 | 6ms]
```

Errors non-zero when no profile is specified and no default is set, or when the named profile does not exist.

### Examples

```sh
teamscli auth logout
teamscli auth logout --profile personal
```

---

## auth default

Get or set the default profile. When `--profile` is given, sets the default; when omitted, prints the current default.

The default profile is used by every command that accepts `--profile` when the flag is not explicitly provided and exactly one profile is not the only candidate.

### Usage

```
teamscli auth default [--profile <name>]
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | (omit to get) | Profile to set as default; omit to print the current default |

### Output

Get:
```
work
[exit:0 | 3ms]
```

Set:
```
default profile set to: work
[exit:0 | 4ms]
```

No default set (get):
```
no default set — run: teamscli auth default --profile <name>
[exit:0 | 3ms]
```

### Examples

```sh
# Print current default
teamscli auth default

# Set default to the "work" profile
teamscli auth default --profile work
```

---

## auth refresh

Force a silent token refresh using the stored refresh token. Saves the new access token back to the Keychain. Normally this is handled automatically by the background daemon or on-demand by any command that calls the Graph API, so explicit use is a debug aid.

### Usage

```
teamscli auth refresh [--profile <name>]
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | resolved default | Profile to refresh |

### Process

1. Loads the Keychain entry for the profile.
2. POSTs a `grant_type=refresh_token` request to `https://login.microsoftonline.com/common/oauth2/v2.0/token`.
3. Distinguishes rejected grants from transport/server failures. Only
   `invalid_grant` directs the user to login again.
4. Saves the new access token and updated expiry back to the Keychain.
5. Renews the Plane A session in headless Chrome when its acquisition time is
   at least 12 hours old or its refresh token is missing. This happens even for
   legacy entries without an acquisition timestamp.
6. Refreshes all five Plane A scopes (ic3, chatsvcagg, spaces, presence,
   Substrate). Plane A failure is non-fatal — exits 0 with a diagnostic line.

### Output
```
refreshed: work (expires 2026-05-21 15:10)
Plane A: refreshed
[exit:0 | 580ms]
```

On Plane A failure:
```
refreshed: work (expires 2026-05-21 15:10)
Plane A refresh: Plane A token refresh failed: … — run: teamscli auth reauth --profile work
[exit:0 | 320ms]
```

### Examples

```sh
teamscli auth refresh
teamscli auth refresh --profile personal
```

---

## Token storage

All credentials are stored as generic-password items in the macOS Keychain:

| Keychain field | Value |
|---|---|
| Service | `teamscli` |
| Account | profile name (e.g. `work`) |
| Password | JSON-encoded credential record |

The JSON credential record contains:

| Field | Description |
|---|---|
| `profile` | Profile name |
| `access_token` | Bearer token for Graph API calls (~1h) |
| `refresh_token` | Token used to obtain new access tokens (~90d) |
| `expires_at` | RFC 3339 timestamp for access token expiry |
| `account` | UPN/email of the signed-in user (e.g. `alice.smith@contoso.com`) |
| `saved_at` | Timestamp when the entry was last written |
| `planea_refresh_token` | Plane A refresh token for `client_id=5e3ce6c0`; omitted when Plane A has not been acquired |
| `planea_acquired_at` | Authorization-code exchange time used for the fixed 24-hour SPA lifetime |

A second Keychain item (`account = __index__`) stores the list of all known profile names, and a third (`account = __default__`) stores the current default profile name.

---

## Background daemon

After `auth login` (or `auth reauth`) succeeds in a terminal session, teamscli
offers to install a macOS launchd agent. It refreshes Graph tokens every 45
minutes and proactively replaces the Plane A SPA session after 12 hours in
headless Chrome. A failed Plane A attempt is retried at the next daemon run.

| Property | Value |
|---|---|
| launchd label | `de.chris-labs.teamscli.<profile>` |
| Plist path | `~/Library/LaunchAgents/de.chris-labs.teamscli.<profile>.plist` |
| Run interval | every 45 minutes |
| Log path | `~/Library/Logs/teamscli/<profile>-refresh.log` |
| Command | `teamscli auth refresh --profile <profile>` |

Manage the daemon directly with `teamscli auth daemon start|stop|status|logs`.

---

## Implementation

| File | Role |
|---|---|
| `cmd/auth.go` | Cobra subcommands: `status`, `logout`, `default`, `refresh`; Layer 1 functions `AuthStatus`, `AuthLogout`, `AuthDefault`, `AuthRefresh`, `formatEntry` |
| `internal/graph/auth.go` | Graph PKCE flow, token refresh, and locked `GetValidToken` |
| `internal/graph/token.go` | Shared typed token-endpoint response decoder |
| `internal/planea/login.go` | Plane A PKCE flow via CDP; raw WebSocket CDP client (ported from slackcli); `PlaneALogin` |
| `internal/planea/tokens.go` | `TokenManager` — per-scope cache, typed refresh classification, reactive renewal |
| `internal/planea/renew.go` | Headless PKCE renewal, proactive age check, needs-interactive flag |
| `internal/planea/skypetoken.go` | `SkypeTokenManager` — acquires and caches the SkypeToken from `api/authsvc/v1.0/authz` |
| `internal/planea/client.go` | Plane A HTTP client; per-host header routing (Bearer scope, X-Skypetoken, X-Stratus-*) |
| `internal/planea/me.go` | Me-snapshot fetcher/cache; bootstraps region; persists to `~/.config/teamscli/<profile>/planea-snapshot.json` |
| `main.go` (`makeLoginRunE`) | Wires `auth login`/`auth reauth` RunE; passes Plane A flow as `whileChromeOpen` callback to `graph.Login`; handles Plane A error (non-fatal) |
| `internal/keychain/keychain.go` | macOS Keychain read/write, `Entry`, and per-profile read-modify-write lock |
| `internal/chrome/chrome.go` | Shared Chrome binary lookup, switches, profile directory, and global lock |
| `internal/daemon/daemon.go` | launchd plist generation, `Install`, `Remove`, `GetStatus`, `FormatStatus` |
