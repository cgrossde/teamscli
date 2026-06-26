# chats

List Microsoft Teams chat conversations (direct messages, group chats, meeting chats).

## Usage

```
teamscli chats list [--type oneOnOne|group|meeting] [--since <date>] [--cursor <cursor>] [--json] [--profile <p>]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--type <chatType>` | *(all types)* | Filter by chat type: `oneOnOne`, `group`, or `meeting` |
| `--since <date>` | *(no filter)* | Only show chats updated on or after this date |
| `--cursor <token>` | *(empty)* | Pagination cursor (the `next_cursor` value from a previous `--json` response, e.g. `cursor:a3f2b1c8`) |
| `--json` | false | Emit NDJSON output instead of plain text |
| `--orig-id` | false | Use native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

`--since` accepts: `YYYY-MM-DD`, `today`, `yesterday`, weekday names (`monday` … `sunday`), or relative offsets `Nd` / `Nw` / `Nm` / `Ny` (e.g. `7d`, `2w`).

## Chat types

| Value | Meaning |
|---|---|
| `oneOnOne` | Direct message between exactly two people |
| `group` | Named or unnamed group chat with three or more participants |
| `meeting` | Chat thread automatically created by a Teams meeting |

Omitting `--type` returns all three types sorted by last activity (most recent first).

## Output format

One chat per two-line block:

```
Ada Lovelace  (oneOnOne)  updated: 2026-05-20
    → teamscli history chat:c94894b7

Platform SDK  (group)  updated: 2026-05-21
    → teamscli history chat:a3f09c11

Sync: travel agents  (meeting)  updated: 2026-05-21
    → teamscli history chat:ec6c3175
```

The display name is derived from:
1. The chat's `topic` field, if set.
2. The comma-joined display names of all members, for chats without a topic.

The `updated` date is `lastUpdatedDateTime` formatted as `YYYY-MM-DD`.

## JSON schema

One object per chat (NDJSON):

| Field | Type | Notes |
|---|---|---|
| `id` | string | Chat ID (native `19:…` string) |
| `short_id` | string | Short ID for this chat, e.g. `chat:ec6c3175` |
| `chatType` | string | `oneOnOne`, `group`, or `meeting` |
| `topic` | string | Chat topic / title; empty string for untitled chats |
| `displayName` | string | Derived display name (topic or joined member names) |
| `lastUpdatedDateTime` | string | RFC 3339 timestamp of last activity |
| `participants` | array of string | Display names of chat members (from expanded `members`) |

```json
{"id":"19:meeting_NjVlMmU1...@thread.v2","short_id":"chat:ec6c3175","chatType":"meeting","topic":"Sync: travel agents","displayName":"Sync: travel agents","lastUpdatedDateTime":"2026-05-21T09:15:00Z","participants":["Ada Lovelace","Bob Martin"]}
```

## Pagination

When more chats exist beyond the current page, a `_pagination` trailer is emitted as the final NDJSON line:

```json
{"_pagination":{"next_cursor":"cursor:a3f2b1c8"}}
```

Pass the `next_cursor` value as `--cursor` to retrieve the next page:

```sh
teamscli chats list --json
teamscli chats list --json --cursor cursor:a3f2b1c8
```

In plain-text mode, the next-page hint is printed at the end of output:

```
→ teamscli chats list --cursor cursor:a3f2b1c8
```

Cursors expire after 24 hours.

## Drill-down hints

Each chat row emits:

```
→ teamscli history chat:<shortId>
```

By default, short IDs are used in drill-down hints (e.g. `chat:ec6c3175`). Pass `--orig-id` to emit native IDs instead.

Use this ref with `teamscli history` to read messages from the chat, or with `teamscli read chat:<shortId>:<messageId>` to fetch a specific message.

## Implementation

Calls `GET /me/chats?$expand=members&$orderby=lastUpdatedDateTime+desc`. When `--type` is set, adds `$filter=chatType eq '<type>'`. When `--since` is set, adds `$filter=lastUpdatedDateTime ge <RFC3339>`. Both filters are combined with `and` when both flags are provided. Members are expanded in the same request to populate `participants` and the display name fallback.

When `--cursor` is passed, pagination uses short opaque tokens (e.g. `cursor:a3f2b1c8`) resolved from the internal cursor cache.