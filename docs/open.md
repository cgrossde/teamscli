# open

Open a Teams or Outlook resource directly in the native desktop app.

## Usage

```
teamscli open <ref> [flags]
```

Accepts the same `<ref>` forms as `teamscli read`. The command constructs the
appropriate deep link URL and dispatches it to the native app via
`open -b <bundleID>` (macOS only). No browser hop, no interstitial.

## Platform support

macOS only. On other platforms the command prints the URL and exits with an
error explaining how to open it manually.

## Teams refs — fully supported

All Teams refs open directly in the Microsoft Teams desktop app
(`com.microsoft.teams2`).

| Ref form | What opens |
|---|---|
| `chat:<id>` | The chat conversation |
| `chat:<id>:<msgId>` | The conversation, scrolled to that message |
| `channel:<id>` | The channel (display name resolved from ID cache) |
| `channel:<id>:<msgId>` | The channel, scrolled to that post |
| `team:<id>` | The team's activity feed |
| `user:<upn-or-short>` | The existing 1:1 chat with that person, or a new draft chat |
| `event:<id>` *(online meeting)* | The Teams meeting join/lobby via `joinWebUrl` |
| `meeting:<id>` | Alias for `event:<id>` — same behaviour |

Channel and team links require `tenantId`, which is read from the Plane A
snapshot cached on disk. If the snapshot is missing, re-run `teamscli auth login`.

### URL construction

Teams deep links use the `https://teams.microsoft.com/l/...` form, delivered
via `open -b com.microsoft.teams2`. This bypasses the browser entirely —
macOS sends the URL as a `kAEGetURL` Apple Event directly to the running Teams
process (or launches it first if not running).

The `msteams:/l/...` single-slash scheme also works in new Teams (v26120.x)
but is not used here — it is undocumented by Microsoft and fragile across
updates. The `-b bundleID` approach is strictly more reliable.

## Outlook refs — limited support

macOS Outlook (`com.microsoft.Outlook`) does not expose a URL scheme that
navigates to a specific email or calendar item. All registered schemes
(`ms-outlook://`, `com.microsoft.office.outlook://`) are confirmed to launch
the app but ignore deep-path navigation on macOS 16.x.

| Ref form | Behaviour |
|---|---|
| `mail:<id>` | Opens Outlook (to wherever it last was) + prints OWA permalink |
| `thread:<id>` | Same |
| `event:<id>` *(non-online-meeting)* | Opens Outlook + prints OWA calendar event link |

The printed OWA URL is a working permalink — paste it in a browser to open the
specific item.

## Flags

- `--url`: Print the URL without launching the app. Exits 0. Useful for scripting or for copying the link.
- `--profile string`: Credential profile to use. Defaults to the profile set by `teamscli auth default`.

## Output format

On success the command prints the URL it opened, then exits:

```
https://teams.microsoft.com/l/chat/19:abc123@unq.gbl.spaces/conversations
[exit:0 | 12ms]
```

For Outlook refs, a note is appended after the URL:

```
https://outlook.office365.com/owa/?ItemID=AQMk...&exvsurl=1&viewmodel=ReadMessageItem
note: macOS Outlook does not support navigating to a specific message via URL — open the link above in a browser, or find the message manually in Outlook
[exit:0 | 45ms]
```

With `--url`, the footer is still present but the app is not launched.

## Examples

```bash
# Open a meeting chat in Teams
teamscli open chat:ec6c3175

# Open a specific chat message in Teams
teamscli open chat:ec6c3175:1716284400000

# Open a channel in Teams
teamscli open channel:5517cd71

# Open a Teams meeting (online event → uses joinWebUrl)
teamscli open event:3e34840a

# Open 1:1 chat with a person (or start new draft)
teamscli open user:alice.example@contoso.com

# Open an email — Outlook opens, OWA link printed
teamscli open mail:a1b2c3d4

# Just print the URL without opening the app
teamscli open --url chat:ec6c3175

# Use a full native ID
teamscli open chat:19:meeting_M2U2NWI5...@thread.v2
```

## Implementation

`cmd/open.go` — `openRef` dispatches on `graph.Ref.Kind`. URL construction is
pure (no network calls for Teams refs). The only network call is for
`RefEvent`/`RefMeeting`, where `graph.GetCalendarEvent` is called to retrieve
`joinWebUrl` and `WebLink`.

- **tenantId** for channel/team links: read from the Plane A snapshot via
  `planea.SnapshotManager.Get` (disk-cached, 7-day TTL — free in the common case).
- **Channel display name** for the URL path segment: resolved from the ID
  cache via `cache.ResolveNative`. Falls back to `"channel"` if not cached
  (Teams ignores this segment for routing).
- **OWA mail URL**: constructed from the native Exchange item ID by converting
  URL-safe base64 (`_` → `/`, `-` → `+`) back to standard base64, then
  percent-encoding the result as the `ItemID` query parameter.
