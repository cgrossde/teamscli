# presence

Read or set your own Microsoft Teams presence status. Only affects the authenticated user.

## Usage

```
teamscli presence get [--json] [--profile <profile>]
teamscli presence set <state> [--profile <profile>]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--profile` | default profile | Credential profile to use |
| `--json` | false | Emit JSON output (`get` only) |

## States (`set`)

| State | Teams UI | Notes |
|---|---|---|
| `active` | Available (green) | Sends Trouter `user.activity` signal; also sets `forcedAvailability` to Available when a non-Available override is active |
| `busy` | Busy (red) | Sets `forcedAvailability` |
| `dnd` | Do not disturb (red) | Sets `forcedAvailability`; notifications silenced |
| `away` | Away (yellow) | Sets `forcedAvailability` |
| `offline` | Appear offline (grey) | Sets `forcedAvailability` |

`busy`, `dnd`, `away`, and `offline` use the Teams `forcedAvailability` REST endpoint — the same path the Teams client uses when you pick a status from the dropdown. The change persists until overridden by another `presence set` call or a Teams client sign-in.

## Output (`get`)

Plain text:

```
Availability: Available
Activity:     Available
Forced:       Available / Available (until 2026-06-18T13:44:12Z)
Device:       Desktop
```

`Forced` is omitted when no override is set. `OOF: yes` is added when your calendar shows Out of Office.

JSON (`--json`):

```jsonc
{
  "availability": "Available",
  "activity":     "Available",
  "deviceType":   "Desktop",
  "lastActiveTime": "2026-06-11T13:31:59Z",
  "forcedAvailability": {
    "availability": "Available",
    "activity":     "Available",
    "expiry":       "2026-06-18T13:44:12Z"
  },
  "calendarData": { "isOutOfOffice": false }
}
```

## Requirements

Plane A credentials required. Run `teamscli auth login` first.

No admin consent required.

## Implementation

`cmd/presence.go` — `presence get` calls `planea.GetPresence` (`GET /v1/me/presence` on `presence.teams.microsoft.com` using `ScopePresence` token). `presence set active` additionally calls `trouter.SetPresence` to send a `user.activity` signal over a transient Trouter WebSocket. All other states call `planea.ForceAvailability` (`PUT /v1/me/forceavailability/`).
