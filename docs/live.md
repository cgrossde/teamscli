# live

Stream real-time Teams events over the Trouter WebSocket. Events are emitted within ~2 seconds of the originating action. Press Ctrl-C to stop.

The stream is open-ended — there is no pagination trailer or natural endpoint. On WebSocket close or error, automatic reconnection occurs with capped exponential backoff (1, 2, 4, 8, 16, 30 s).

## Usage

```
teamscli live [flags]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--in <ref>` | (none) | Scope events to a specific conversation. Repeatable. Values: `chat:<id>`, `team:<teamId>/channel:<channelId>`. When set, presence events are dropped. |
| `--type <kind>` | all types | Filter to one event type. Repeatable. Values: `message`, `mention`, `reply`, `reaction`, `call`, `edit`, `delete`, `presence` |
| `--json` | false | Emit NDJSON output (one object per line, no footer) |
| `--pretty` | false | ANSI-coloured output |
| `--profile` | default profile | Credential profile to use |

## Requirements

`live` requires Plane A credentials with the `IC3` scope:

```bash
teamscli auth login --profile <name>
teamscli live --profile <name>
```

If credentials lack the `IC3` scope, the connection will be refused. Re-authenticate with `teamscli auth reauth --profile <name>`.

## Real-time event taxonomy

Events are emitted as they occur on Trouter. The stream captures message lifecycle (create, edit, delete), reactions, @mentions, threaded replies, call events, and user presence changes.

| `type` | `event` example | What it represents |
|---|---|---|
| `message` | "sent a message" | New chat or channel post |
| `mention` | "mentioned you" | Message containing an @mention of the self user |
| `reply` | "replied" | Threaded reply in a channel |
| `reaction` | "reacted 👍" | Emoji reaction on a message |
| `edit` | "edited message" | Message edited by the sender (live-only) |
| `delete` | "deleted message" | Message deleted (live-only) |
| `call` | "started a call" or "ended a call" | Call lifecycle event (started, ended, missed) |
| `presence` | "presence changed" | User presence status or activity change (live-only) |

**`subtype` values:**
- `like`, `heart`, `laugh`, `surprised`, `sad`, `angry` — for `reaction`
- `started`, `ended`, `missedCall` — for `call`
- (empty string for most types)

**Surface detection:**
- Chat: `19:*@unq.gbl.spaces`, `19:*@thread.v2`, `19:meeting_*@thread.v2`
- Channel: `19:*@thread.tacv2`, `19:*@thread.skype`

### Message events

```json
{"event":"sent a message","type":"message","subtype":"","from":"Alice Smith","from_mri":"8:orgid:alice-uuid","createdDateTime":"2026-06-03T14:32:01Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a","sourceRef":"chat:8d4f2e1a:1700000000123","clientMessageId":"abc-123"}
```

### Mention events

```json
{"event":"mentioned you","type":"mention","subtype":"","from":"Bob Jones","from_mri":"8:orgid:bob-uuid","createdDateTime":"2026-06-03T14:33:00Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a","sourceRef":"chat:8d4f2e1a:1700000000456","clientMessageId":"xyz-789"}
```

### Reply events

Threaded replies in channels.

```json
{"event":"replied","type":"reply","subtype":"","from":"Carol Chen","from_mri":"8:orgid:carol-uuid","createdDateTime":"2026-06-03T14:34:00Z","isRead":false,"surface":"channel","ref":"team:abc/channel:def","channel":{"ref":"team:abc/channel:def"},"sourceRef":"team:abc/channel:def:1700000000789","clientMessageId":"reply-001"}
```

### Reaction events

```json
{"event":"reacted 👍","type":"reaction","subtype":"like","from":"Bob Jones","from_mri":"8:orgid:bob-uuid","createdDateTime":"2026-06-03T14:35:00Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a","sourceRef":"chat:8d4f2e1a:1700000000123","emoji":"👍","clientMessageId":"abc-123"}
```

### Edit events (live-only)

```json
{"event":"edited message","type":"edit","subtype":"","from":"Alice Smith","from_mri":"8:orgid:alice-uuid","createdDateTime":"2026-06-03T14:36:00Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a","sourceRef":"chat:8d4f2e1a:1700000000123","clientMessageId":"abc-123"}
```

### Delete events (live-only)

```json
{"event":"deleted message","type":"delete","subtype":"","from":"Alice Smith","from_mri":"8:orgid:alice-uuid","createdDateTime":"2026-06-03T14:37:00Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a"}
```

### Call events

```json
{"event":"started a call","type":"call","subtype":"started","createdDateTime":"2026-06-03T14:38:00Z"}
```

```json
{"event":"ended a call","type":"call","subtype":"ended","createdDateTime":"2026-06-03T14:45:00Z"}
```

```json
{"event":"missed call","type":"call","subtype":"missedCall","createdDateTime":"2026-06-03T14:46:00Z"}
```

### Presence events (live-only)

```json
{"event":"presence changed","type":"presence","subtype":"","createdDateTime":"2026-06-03T14:39:00Z","mri":"8:orgid:bob-uuid","user":"bob@example.com","availability":"Busy","activity":"InACall"}
```

**Availability values:** `Available`, `Busy`, `Away`, `DoNotDisturb`, `Offline`

**Activity values:** `Available`, `InACall`, `InAConferenceCall`, `InAMeeting`, `Presenting`, `Focusing`, `Away`, `Offline`, `OffWork`, etc.

### Synthetic reconnection event (JSON mode only)

Emitted in `--json` mode after the WebSocket reconnects following a close or error.

```json
{"type":"_reconnect","createdDateTime":"2026-06-03T14:40:00Z"}
```

## JSON schema

| Field | Type | Present when | Notes |
|---|---|---|---|
| `event` | string | always | Human-readable verb: "sent a message", "mentioned you", "reacted 👍", etc. |
| `type` | string | always | `message` \| `mention` \| `reply` \| `reaction` \| `edit` \| `delete` \| `call` \| `presence` \| `_reconnect` |
| `subtype` | string | not `presence`, not `call` (start/end), not `_reconnect` | Raw server value: `like`, `heart`, `started`, `ended`, `missedCall`, etc. Empty string when omitted. |
| `from` | string | message-like types (`message`, `mention`, `reply`, `reaction`, `edit`, `delete`) | Display name of the sender or reactor. |
| `from_mri` | string | message-like types (`message`, `mention`, `reply`, `reaction`, `edit`, `delete`) | MRI of the sender or reactor. |
| `createdDateTime` | string | always | RFC 3339 timestamp of the event. |
| `isRead` | bool | message-like types | Server-authoritative read state. |
| `surface` | string | message-like types with `sourceThreadId` | `chat` or `channel`. |
| `chatId` | string | `surface=chat` | Native chat ID for direct references. |
| `ref` | string | message-like types with `sourceThreadId` | Short-form ref: `chat:<8hex>` or `team:<8hex>/channel:<8hex>`. Pass to `teamscli history`. |
| `sourceRef` | string | message-like types with `sourceMessageId` | Direct message ref: `chat:<8hex>:<msgId>` or `team:<8hex>/channel:<8hex>:<msgId>`. Pass to `teamscli read`. |
| `channel` | object | `surface=channel` | `{ "ref": "team:<8hex>/channel:<8hex>" }` |
| `clientMessageId` | string | message-like types | Client-side unique ID for idempotency (live-only guarantee). |
| `emoji` | string | `type=reaction` | Single emoji character: `👍`, `❤`, `😂`, etc. |
| `mri` | string | `type=presence` | MRI of the user whose presence changed. |
| `user` | string | `type=presence` | UPN or email of the user. |
| `availability` | string | `type=presence` | Availability state: `Available`, `Busy`, `Away`, `DoNotDisturb`, `Offline`. |
| `activity` | string | `type=presence` | Activity: `Available`, `InACall`, `InAConferenceCall`, `InAMeeting`, `Presenting`, `Focusing`, `Away`, `OffWork`, `Offline`, etc. |

## Filters

**`--in <ref>` (repeatable)**

Scope events to a conversation. When set, presence events are dropped (presence is not scoped to conversations).

```bash
# Only events in one chat
teamscli live --in chat:abc123 --json

# Only events in a channel
teamscli live --in team:xyz/channel:def --json

# Multiple conversations (show events from either)
teamscli live --in chat:abc123 --in team:xyz/channel:def --json
```

**`--type <kind>` (repeatable)**

Filter to specific event types. Default: all types.

```bash
# Only reactions and edits
teamscli live --type reaction --type edit --json

# Only presence changes
teamscli live --type presence --json

# Exclude presence: list all but presence
teamscli live --type message --type mention --type reply --type reaction --type edit --type delete --type call --json
```

**Calendar events**

The `calendar` type is not supported in `live`. To monitor calendar notifications, use:

```bash
teamscli activity --type calendar
```

## Output format

### Plain text

Events are printed with time, actor, action, and a drill-down hint:

```
[14:32] Alice Smith sent a message · chat:8d4f2e1a
    → teamscli read chat:8d4f2e1a:1700000000123

[14:33] Bob Jones reacted 👍 · chat:8d4f2e1a
    → teamscli read chat:8d4f2e1a:1700000000123

[14:34] Carol Chen replied · team:abc/channel:def
    → teamscli read team:abc/channel:def:1700000000789

[14:39] 8:orgid:bob-uuid presence changed · 8:orgid:bob-uuid
    Busy / InACall
```

**Drill-down rules:**
- `message` / `mention` / `reply` / `reaction` / `edit` / `delete` → `teamscli read <sourceRef>` (direct link to the message)
- `call` → no drill-down (no associated message)
- `presence` → no drill-down; shows MRI and availability/activity

### JSON (NDJSON)

One event object per line. No footer, no pagination trailer. Stream continues indefinitely until Ctrl-C.

```jsonc
{"event":"sent a message","type":"message","subtype":"","from":"Alice Smith","from_mri":"8:orgid:alice-uuid","createdDateTime":"2026-06-03T14:32:01Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a","sourceRef":"chat:8d4f2e1a:1700000000123","clientMessageId":"abc-123"}
{"event":"mentioned you","type":"mention","subtype":"","from":"Bob Jones","from_mri":"8:orgid:bob-uuid","createdDateTime":"2026-06-03T14:33:00Z","isRead":false,"surface":"chat","chatId":"19:abc123@unq.gbl.spaces","ref":"chat:8d4f2e1a","sourceRef":"chat:8d4f2e1a:1700000000456","clientMessageId":"xyz-789"}
{"type":"_reconnect","createdDateTime":"2026-06-03T14:40:00Z"}
```

## Reconnection

When the WebSocket closes (network error, idle timeout, server shutdown), `live` automatically reconnects with capped exponential backoff:

- 1 s, then 2 s, then 4 s, then 8 s, then 16 s, then 30 s (capped)

Reconnection is transparent in plain-text mode. In `--json` mode, a synthetic `{"type":"_reconnect"}` event is emitted after each reconnect, allowing the agent to detect and react to connectivity events.

## Exit codes

| Code | Condition |
|---|---|
| 0 | Stream ended by Ctrl-C (SIGINT) or SIGTERM |
| 1 | Fatal error: auth failure, bad flags, WebSocket refused, or Plane A connection error |

## Smoke test (manual)

Verify `live` streams real-time events and reconnects gracefully:

1. **Start a live stream (JSON mode for clarity):**
   ```bash
   teamscli auth login --profile test
   teamscli live --json --profile test
   ```

2. **In a separate terminal, generate events:**
   - Send a message to yourself or the monitored chat
   - Edit the message
   - React with a thumbs-up
   - Delete the message
   - Change your presence to Busy from your phone or Teams client

3. **Expected result:**
   - 5 NDJSON event lines appear within ~2 seconds each
   - Each line is a complete, parseable JSON object

4. **Test reconnection:**
   - Toggle Wi-Fi or network for ~5 seconds
   - Observe the stream pause
   - When network resumes, a `{"type":"_reconnect"}` event appears
   - Subsequent events continue flowing normally

## Examples

```bash
# Stream all events as JSON
teamscli live --json --profile work

# Stream reactions and edits only
teamscli live --type reaction --type edit --profile work

# Monitor a specific chat
teamscli live --in chat:abc123 --json --profile work

# Monitor a channel
teamscli live --in team:xyz/channel:def --profile work

# ANSI-coloured output
teamscli live --pretty --profile work

# Stream with presence changes (no --in filter)
teamscli live --type presence --json --profile work

# Grep for mentions in a background stream
teamscli live --json --profile work | jq 'select(.type == "mention")'
```

## Implementation

`cmd/live.go` connects to Trouter via Plane A and streams events from the `IC3` scope.

**Sequence:**
1. Resolves credentials from `~/.config/teamscli/<profile>/credentials.json`.
2. Initializes Plane A IC3 WebSocket connection.
3. Subscribes to requested event types and conversation filters (if `--in` or `--type` flags are set).
4. Reads and emits events until Ctrl-C or fatal error.
5. On WebSocket close, automatically reconnects with exponential backoff.
6. In `--json` mode, emits `{"type":"_reconnect"}` after each reconnect.
7. In plain-text mode, annotates reconnection events in the output footer (not as printed lines).

**Reconnection logic:**
- Backoff delays: 1, 2, 4, 8, 16, 30 s (capped)
- Resets to 1 s on successful connection
- Max retries: unbounded (retries indefinitely until Ctrl-C)

