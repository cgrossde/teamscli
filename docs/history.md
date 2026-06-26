# history

List messages in a chat or channel in reverse-chronological order, with pagination support.

## Usage

```
teamscli history <ref> [flags]
```

`<ref>` must be one of:

- `chat:<chatId>` — messages from a 1:1, group, or meeting chat
- `channel:<channelId>` — messages from a channel; the team ID is resolved from the ID cache (use the short form `channel:<8hex>` or the native `19:…@thread.tacv2` ID)
- `team:<teamId>/channel:<channelId>` — same as above; accepted for backward compatibility

Any other ref kind (e.g. `chat:<id>:<msgId>`) is rejected with a usage error.

> **Channel history:** `channel:` and `team:<id>/channel:<id>` refs are served via the
> Plane A CSA backend — no admin consent required. Requires `auth reauth` if your profile
> was created before Phase 3 (`plane-a: acquired` must show in `auth status`).

## Flags

| Flag | Default | Description |
|---|---|---|
| `--limit N` | 20 | Maximum number of messages to return per page |
| `--since <date>` | (none) | Return only messages on or after this date |
| `--before <date>` | (none) | Return only messages on or before this date |
| `--type <kind>` | (all) | Filter by message type: `message`, `recording`, `callStarted`, `callEnded`, `transcriptAvailable`, `membersAdded`, `membersRemoved`, `chatRenamed`, `appEvent`. `message` matches only user messages; all other values match system event kinds. |
| `--cursor <token>` | (none) | Pagination cursor (the `next_cursor` value from a previous `--json` response, e.g. `cursor:a3f2b1c8`) |
| `--pretty` | false | Render HTML message bodies with ANSI formatting |
| `--json` | false | Emit NDJSON output (one object per line) |
| `--orig-id` | false | Use native Graph IDs in drill-down hints instead of short IDs |
| `--profile` | default profile | Credential profile to use |

### Date flag formats

`--since` and `--before` accept:

| Format | Example | Meaning |
|---|---|---|
| `YYYY-MM-DD` | `2026-05-01` | Absolute date |
| `Nd` | `7d` | N days ago |
| `Nw` | `2w` | N weeks ago |
| `Nm` | `1m` | N months ago |
| `Ny` | `1y` | N years ago |
| `today` | `today` | Start of today |
| `yesterday` | `yesterday` | Start of yesterday |
| `tomorrow` | `tomorrow` | Start of tomorrow |
| Weekday name | `monday` | Most recent past Monday |

> **Meeting chat date filtering:** Regular chats support server-side `$filter` on
> `createdDateTime`. Meeting-type chats (IDs containing `@thread.v2`) do not — the
> Graph API rejects the filter with a 400. For those chats, `teamscli` automatically
> falls back to fetching pages newest-first and stopping once all messages on a page
> predate `--since`. **Once the drain fallback is triggered, the `--cursor`
> pagination cursor is not available for that query** — the full result was already
> consumed. Use a narrow `--since` window for high-volume meeting chats to keep
> fetches manageable.

## Output format

### Plain text

One block per message, separated by blank lines:

```
Alice Smith · 2026-05-21 09:14
Hey, are you joining the standup?
→ teamscli read channel:6b88f345:1716284400000

Bob Jones · 2026-05-21 09:15
Yes, give me 2 mins.
→ teamscli read channel:6b88f345:1716284460000
```

Drill-down hints (`→ teamscli read <ref>`) are emitted for **channel messages** only. Chat messages do not carry a per-message hint; use `teamscli read chat:<id>:<msgId>` with the message `id` if you need to navigate directly.


**Inline images** in HTML message bodies are replaced with a placeholder:

```
[image-abc123.png → teamscli read blob:a3f2b1c8]
```

**SharePoint file attachments** appear as indented lines with a download hint:

```
  [file] proposal.pdf
  → teamscli read blob:7c1e9d22
```
Reactions appear as a summary line (using `×` to separate the emoji name from the count):

```
Reactions: like ×3  heart ×1
```

When more pages exist a footer line is printed:

```
→ teamscli history chat:ec6c3175 --cursor cursor:a3f2b1c8
```

### JSON (NDJSON)

One message object per line. Filtered and intermediate events are omitted. The final line is a `_pagination` trailer when more pages exist.

```jsonc
{"id":"1779460282710","type":"message","from":"Smith, Alice","createdDateTime":"2026-05-22T14:31:22.71Z","body":"Hi team, Monday May 25th…"}
{"id":"1779200810865","type":"recording","createdDateTime":"2026-05-19T14:26:50.865Z","recordingName":"Weekly Sync Recording-….mp4","recordingUrl":"https://contoso-my.sharepoint.com/…","recordingDuration":"22m59s"}
{"id":"1779200783229","type":"callEnded","createdDateTime":"2026-05-19T14:26:23.229Z"}
{"id":"1779199404080","type":"transcriptAvailable","createdDateTime":"2026-05-19T14:03:24.08Z"}
{"_pagination":{"next_cursor":"cursor:a3f2b1c8"}}
```

When there are no further pages the `_pagination` trailer is **not** emitted.

## JSON schema

### Human message (`type: "message"`)


```jsonc
{
  "id":              "1779460282710",
  "type":            "message",
  "from":            "Smith, Alice",
  "createdDateTime": "2026-05-22T14:31:22.71Z",
  "body":            "Hi team, Monday May 25th…",
  // optional:
  "replyToId":   "1779460200000",
  "attachments": [{ "id": "…", "contentType": "reference", "contentUrl": "https://…", "name": "report.pdf" }],
  "reactions":   [{ "reactionType": "like" }],
  // present when message contains inline images or SharePoint attachments:
  "blobs": [
    { "id": "blob:a3f2b1c8", "source": "image",      "url": "https://...api.asm.skype.com/..." },
    { "id": "blob:7c1e9d22", "source": "attachment",  "url": "https://contoso.sharepoint.com/...", "name": "report.pdf" }
  ]
}
```

### Recording (`type: "recording"`)


```jsonc
{
  "id":                "1779200810865",
  "type":              "recording",
  "createdDateTime":   "2026-05-19T14:26:50.865Z",
  "recordingName":     "Meeting Recording-….mp4",
  "recordingUrl":      "https://contoso-my.sharepoint.com/…",
  "recordingDuration": "22m59s"             // formatted; raw ISO 8601 is dropped
}
```

### System event

```jsonc
{
  "id":              "1779200783229",
  "type":            "callEnded",           // camelCase kind — use directly with --type filter
  "createdDateTime": "2026-05-19T14:26:23.229Z"
}
```

**`type` values for system events** (camelCase; plain-text shows human form in brackets):

| `type` | Plain-text label | What it means |
|---|---|---|
| `recording` | `[recording]` | Meeting recording completed |
| `callStarted` | `[call started]` | Meeting/call began |
| `callEnded` | `[call ended]` | Meeting/call ended |
| `transcriptAvailable` | `[transcript available]` | Transcript ready |
| `membersAdded` | `[members added]` | Participants joined |
| `membersRemoved` | `[members removed]` | Participants left |
| `chatRenamed` | `[chat renamed]` | Chat display name changed |
| `appEvent` | `[app event]` | Teams app installed/removed |

> Internal housekeeping events (meeting policy updates, channel/team lifecycle, policy violations, and unrecognised event types) are silently filtered — they never appear in either plain-text or JSON output.

### Pagination trailer

Emitted as the last line when the current page is not the last:

```jsonc
{
  "_pagination": {
    "next_cursor": "cursor:a3f2b1c8"
  }
}
```

Pass the `next_cursor` value verbatim as `--cursor` to retrieve the next page. The token is opaque and valid for 24 hours.

## Examples

```bash
# Last 20 messages in a chat
teamscli history chat:ec6c3175

# Last 50 messages
teamscli history chat:ec6c3175 --limit 50

# Messages from the past week
teamscli history chat:ec6c3175 --since 7d

# Only recording events (find all meeting recordings in a chat)
teamscli history chat:845560b5 --type recording

# Only user messages (skip all system events)
teamscli history chat:ec6c3175 --type message

# Only call-ended events, as JSON
teamscli history chat:ec6c3175 --type callEnded --json

# Only transcript-available events
teamscli history chat:845560b5 --type transcriptAvailable

# NDJSON, pipe to jq
teamscli history chat:ec6c3175 --json | jq 'select(.type == "message") | .from'

# Paginate
teamscli history chat:ec6c3175 --json
teamscli history chat:ec6c3175 --json --cursor cursor:a3f2b1c8

# Pretty-print with ANSI body rendering
teamscli history chat:ec6c3175 --pretty
```

## Implementation

`cmd/history.go` accepts only `RefChat` and `RefChannel` refs — all other kinds return an error before any network call.

**Cursor handling:** `--cursor cursor:XXXXXXXX` tokens are resolved to their raw URLs via `cache.ResolveCursor` before being passed to the backend. New cursors returned by the backend are stored via `cache.StoreCursor` and emitted as `cursor:XXXXXXXX` tokens (24h TTL).

Without `--cursor` (or after cursor expansion):

- `RefChat` → `graph.ListChatMessages(ctx, c, chatID, limit, since, before)` — Graph API
- `RefChannel` → `planea.FetchChannelMessages(ctx, pc, profile, teamID, channelID, limit, since, before, cursor)` — Plane A CSA backend (`internal/planea/channels.go`)

For channel messages, `FetchChannelMessages` calls `GET /api/csa/<region>/api/v1/teams/<csaTeamId>/channels/<channelId>?pageSize=N`. The CSA team ID (thread format, e.g. `19:…@thread.skype`) differs from the Graph GUID — it is looked up from the Plane A me-snapshot's `ChannelTeams` map and refreshed once on miss. `ThreadActivity/*` messages (membership events) and ghost messages (empty content with no sender) are filtered out before return.

JSON output calls `graph.FormatMessageJSON(m, blobs)` per message. Blob identification (`identifyMessageBlobs` in `cmd/blobs.go`) runs before formatting for each message: inline `<img>` tags are replaced with `[name → teamscli read blob:<id>]` placeholders in the body, and a `blobs[]` array is added to the JSON object when blobs are present. The `--type` filter uses `graph.MessageType(m)` which returns the same string as the JSON `type` field. Plain-text output calls `graph.FormatMessageWithAttachmentBlobIDs`. The `containerRef` string (`chat:<shortId>` or `channel:<shortId>`) is threaded through to produce the `→ teamscli read` drill-down hint.

Chat list functions attempt server-side `$filter` first. On a 400 response indicating the filter is unsupported (meeting-type chats), they fall back to `drainMessages` in `internal/graph/drain.go`, which pages through results client-side. When the drain fallback fires, no cursor is available for that query.