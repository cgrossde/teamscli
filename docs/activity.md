# activity

Show your recent Microsoft Teams activity from the Teams notifications feed (`48:notifications` via Plane A).

Activity includes: reactions on your messages, calendar invites and updates, missed calls, @mentions, and replies.

## Usage

```
teamscli activity [flags]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--since <date>` | (none) | Rescan activity at or after this date. Implies `--full` (the persisted cursor is ignored and reset) unless `--cursor` is given. |
| `--unread` | false | Show only items where `isRead` is false |
| `--type <kind>` | all types | Filter to one activity type. Repeatable. Values: `mention`, `reply`, `reaction`, `call`, `calendar`, `message` |
| `--full` | false | Ignore the persisted cursor; re-scan from `--since`. Saves the new cursor position when done. |
| `--cursor <token>` | (none) | Override the persisted cursor explicitly with a raw syncState URL |
| `--json` | false | Emit NDJSON output (one object per line, no footer) |
| `--orig-id` | false | Use native IDs instead of short IDs in drill-down hints |
| `--profile` | default profile | Credential profile to use |

### Date flag formats

`--since` accepts:

| Format | Example | Meaning |
|---|---|---|
| `YYYY-MM-DD` | `2026-05-01` | Absolute date |
| `Nd` | `7d` | N days ago |
| `Nw` | `2w` | N weeks ago |
| `Nm` | `1m` | N months ago |
| `Ny` | `1y` | N years ago |
| `today` | `today` | Start of today |
| `yesterday` | `yesterday` | Start of yesterday |
| Weekday name | `monday` | Most recent past Monday |

## Plane A notifications feed

`activity` reads the Teams internal `48:notifications` virtual conversation via Plane A — the same feed the Teams bell icon reads. This surfaces channel @mentions, reactions, and calendar notifications that the earlier Graph v1 implementation could not access.

**Activity types:**

| `type` | `event` example | What it represents |
|---|---|---|
| `reaction` | "reacted 👍" | Someone reacted to one of your messages |
| `calendar` | "invited you to a meeting" | A calendar notification (meeting created, updated, forwarded, cancelled) |
| `call` | "missed call" | A missed incoming call |
| `mention` | "mentioned you" | An @mention of you in a chat or channel |
| `reply` | "replied" | A reply to your message |
| `message` | "sent a message" | Fallback for any other activity type |

**`subtype` values observed** (the raw server field):
- `like`, `heart`, `laugh`, `surprised`, `sad`, `angry` — for `reaction`
- `privateMeetingCreated`, `privateMeetingUpdated`, `privateMeetingForwarded`, `privateMeetingCanceled`, `delegateMeetingCreated`, `delegateMeetingUpdated` — for `calendar`. Unmapped calendar subtypes render as `calendar: <words>` (e.g. `calendar: private meeting rescheduled`).
- `missedCall` — for `call`

**Surface detection** is derived from `sourceThreadId`:
- Thread IDs ending in `@thread.tacv2` or `@thread.skype` → `channel`
- All other formats (`@unq.gbl.spaces`, `@thread.v2`, etc.) → `chat`

### Incremental cursor

Each run persists the server's `syncState` cursor to `~/.config/teamscli/<profile>/activity-cursor.json`. The next run sends this cursor back, returning only notifications since the last call.

`--full` (implied by `--since`) re-scans from `--since` and resets the cursor to current head, so the next incremental run picks up from that point.

Items are sorted newest first by event time; the feed itself is ordered by arrival. When nothing is returned, plain text says so: `no new activity since the last run` (with a `→ teamscli activity --since 7d` hint) for an incremental run, `no activity in the requested window` for a rescan.

If the server rejects the cursor (stale, corrupted, or from a different profile):
```
activity cursor invalid or expired — run with --full to reset
```

## Output format

### Plain text

Numbered items, one block each:

```
[1] Smith, Alice updated a meeting · 2026-06-01 17:34
    weekly platform sync
    → teamscli calendar show event:43496d27

[2] Smith, Alice invited you to a meeting · 2026-05-29 15:49
    Q3 Planning Sync
    → teamscli history chat:a3f9c120  (meeting chat)

[3] Jones, Bob missed call · 2026-05-28 09:36

[4] Chen, Carol reacted 👍 · 2026-05-27 22:29
    on: Build is green ✓
    → teamscli read chat:7b3a1d92:1779894571878

For channel-surface items the header shows `#channel-name`:

```
[5] #general · Alice Smith mentioned you · 2026-05-21 09:14
    Hey @you, can you review the PR?
    → teamscli read channel:5517cd71:1700000000
```

**Drill-down rules:**
- `reaction` / `mention` / `reply` → `teamscli read <sourceRef>` (direct link to the source message)
- `calendar` with a Graph-compatible AAMk event ID → `teamscli calendar show event:<short>` (full event detail: attendees, join URL, response status)
- `calendar` with a meeting chat but no AAMk event ID → `teamscli history chat:<short>  (meeting chat)` — links to in-meeting messages and recordings, not the calendar entry. AQMk-format event IDs cannot be resolved via `calendar show` in this tenant.
- `calendar` with neither → `teamscli history <threadRef>` (fallback to thread)
- `call` → no drill-down (no associated thread or chat)
- Reaction preview is prefixed with `on:` to distinguish it from a message sent by the actor

### JSON (NDJSON)

One activity object per line. The final line is always a `_pagination` trailer.

**reaction:**
```jsonc
{
  "event":           "reacted 👍",
  "type":            "reaction",
  "subtype":         "like",
  "from":            "Chen, Carol",
  "from_mri":        "8:orgid:7b3a1d92-0000-0000-0000-000000000001",
  "createdDateTime": "2026-05-27T20:29:07Z",
  "isRead":          false,
  "surface":         "chat",
  "chatId":          "19:7b3a1d92-...@unq.gbl.spaces",
  "ref":             "chat:7b3a1d92",
  "sourceRef":       "chat:7b3a1d92:1779894571878"
}
```

**calendar:**
```jsonc
{
  "event":           "updated a meeting",
  "type":            "calendar",
  "subtype":         "privateMeetingUpdated",
  "from":            "Smith, Alice",
  "createdDateTime": "2026-05-28T14:16:15Z",
  "isRead":          false,
  "calendarRef":     "event:43496d27",
  "actionUrl":       "https://teams.microsoft.com/l/meeting/details/?eventId=AAMk…"
}
```

**call:**
```jsonc
{
  "event":           "missed call",
  "type":            "call",
  "subtype":         "missedCall",
  "from":            "Jones, Bob",
  "createdDateTime": "2026-05-28T07:36:03Z",
  "isRead":          false
}
```

**Pagination trailer:**
```jsonc
{"_pagination": {"has_more": true, "cursor": "https://teams.cloud.microsoft/api/chatsvc/emea/…"}}
```
or `"has_more": false` when there are no more items.

## JSON schema

| Field | Type | Present when | Notes |
|---|---|---|---|
| `event` | string | always | Human-readable verb: "reacted 👍", "invited you to a meeting", "missed call", etc. Same string as plain-text. |
| `type` | string | always | `mention` \| `reply` \| `reaction` \| `call` \| `calendar` \| `message` |
| `subtype` | string | always | Raw server value: `like`, `privateMeetingCreated`, `missedCall`, etc. Empty string when the server omits it. |
| `from` | string | always | Display name of the actor. |
| `from_mri` | string | not `calendar`, not `call` | MRI of the actor. Omitted for `calendar` and `call` (server provides no meaningful actor MRI), and when the server omits the field. |
| `createdDateTime` | string | always | RFC 3339 timestamp. |
| `isRead` | bool | always | Server-authoritative read state. |
| `surface` | string | when `sourceThreadId` known | `chat` or `channel`. Omitted for `calendar` and `call`. |
| `chatId` | string | `surface=chat` | Native chat ID. |
| `ref` | string | when `sourceThreadId` known | Short-form ref: `chat:<8hex>` or `channel:<8hex>`. Pass to `teamscli history`. |
| `sourceRef` | string | when `sourceMessageId` known | Direct message ref: `chat:<8hex>:<msgId>`. Pass to `teamscli read`. |
| `calendarRef` | string | `calendar` with AAMk eventId | `event:<8hex>`. Pass to `teamscli calendar show`. |
| `actionUrl` | string | `calendar` | Full `teams.microsoft.com/l/meeting/details/…` deeplink. |
| `channel` | object | `surface=channel` | `{ "ref": "channel:<8hex>", "name": "<8hex>" }` |

## Examples

```bash
# Incremental — only what's new since last run
teamscli activity

# Re-scan the past 7 days, reset cursor to current head
teamscli activity --since 7d

# Show only unread items
teamscli activity --unread

# Filter to reactions only
teamscli activity --type reaction

# Filter to calendar notifications
teamscli activity --type calendar

# Filter to mentions and replies
teamscli activity --type mention --type reply

# JSON output, then follow pagination
teamscli activity --json
teamscli activity --json --cursor "<cursor from _pagination.cursor>"

# Pipe reactions to jq
teamscli activity --json | jq 'select(.type == "reaction")'

# Open every meeting invite in the feed via calendar show
teamscli activity --type calendar --json \
  | jq -r 'select(.calendarRef) | .calendarRef' \
  | xargs -I{} teamscli calendar show {}
```

## Implementation

`cmd/activity.go` calls `planea.GetNotifications` in `internal/planea/activity.go`.

`GetNotifications`:
1. Loads the persisted cursor from `~/.config/teamscli/<profile>/activity-cursor.json`.
2. GETs `/api/chatsvc/<region>/v1/users/ME/conversations/48:notifications/messages?startTime=<ms>&pageSize=50`, or uses the cursor URL for incremental fetch.
3. Parses each notification: skips deleted items, maps `activityType` → `type`, derives `surface` from `sourceThreadId` suffix, extracts `isRead` from `properties.isread`, extracts `CalendarEventID` from the `?eventId=AAMk…` query param in `customTapAction`.
4. `EventName()` method on `NotificationItem` is the single source of truth for the human-readable `event` string — used by both plain-text and JSON.
5. Returns items and the `syncState` URL from `_metadata.syncState`.

`cmd/activity.go` always saves the returned cursor, upserts source thread IDs into the id-cache for subsequent `read`/`history`/`calendar show` calls.

