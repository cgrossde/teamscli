# meetings

Browse Teams meetings sourced from your Outlook calendar and fetch transcripts from SharePoint recordings.

## Subcommands

| Subcommand | Description |
|---|---|
| `meetings list` | List upcoming/recent Teams meetings from your calendar |
| `meetings show <eventId>` | Show full details for one meeting (alias for `calendar show`) |
| `meetings transcript [chat:chatId]` | Fetch the full speaker-attributed transcript for the latest or an explicitly selected recording |
| `meetings recordings <chat:chatId>` | List recording URLs from a meeting chat |

---

## `meetings list`

### Usage

```
teamscli meetings list [--since <date>] [--before <date>] [--limit N] [--json] [--profile <name>]
```

### How it works

`meetings list` calls `/me/calendarView` (requires `Calendars.Read`) and filters the results client-side to events where `isOnlineMeeting = true`. This avoids the `OnlineMeetings.Read` scope entirely.

Default window: today at midnight through the next 7 days. Default limit: 50 events.

### Flags

| Flag | Type | Description |
|---|---|---|
| `--since <date>` | string | Start of the calendar window (default: today) |
| `--before <date>` | string | End of the calendar window (default: today + 7 days) |
| `--limit N` | int | Maximum number of calendar events to fetch before filtering (default: 50) |
| `--json` | bool | Emit NDJSON output |
| `--orig-id` | bool | Print native Graph IDs instead of short IDs in drill-down hints |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

`--since` and `--before` accept: `YYYY-MM-DD`, `Nd`/`Nw`/`Nm`/`Ny` (e.g. `7d`, `2w`), `today`, `yesterday`, or a weekday name (e.g. `monday`).

### Output format

#### Plain text

```
2026-05-21 14:00  Weekly Engineering Sync
  join: https://teams.microsoft.com/l/meetup-join/...
  → teamscli calendar show AAMkADI...

2026-05-22 09:00  1:1 with Manager
  join: https://teams.microsoft.com/l/meetup-join/...
  → teamscli calendar show AAMkADJ...

[exit:0 | 420ms]
```

The join URL is omitted when the event has none. The drill-down hint uses `calendar show` because that is the underlying command (meeting event IDs are calendar event IDs).

#### JSON mode (`--json`)

One NDJSON object per meeting. No `[exit:N | Xms]` footer.

### JSON schema (`meetings list --json`)

```json
{
  "id":        "string — calendar event ID (use with meetings show / calendar show)",
  "short_id":  "string — short ID alias (usable in place of id)",
  "subject":   "string — meeting title",
  "start":     { "dateTime": "string — ISO 8601", "timeZone": "string" },
  "end":       { "dateTime": "string — ISO 8601", "timeZone": "string" },
  "organizer": "string — organizer email address",
  "joinUrl":   "string — Teams join URL, or empty string"
}
```

---

## `meetings show`

### Usage

```
teamscli meetings show <eventId> [--show-body] [--json] [--orig-id] [--profile <name>]
```

`<eventId>` is the calendar event ID — the `id` field from `meetings list --json` or from `calendar list --json`.

This subcommand is an alias for `teamscli calendar show <eventId>`. It calls `GET /me/events/<id>` and displays the same output.

### Flags

| Flag | Type | Description |
|---|---|---|
| `--show-body` | bool | Include the event body/description in the output |
| `--json` | bool | Emit a single NDJSON object |
| `--orig-id` | bool | Print native Graph IDs instead of short IDs |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

### JSON schema (`meetings show --json`)

```json
{
  "id":        "string",
  "short_id":  "string — short ID alias (usable in place of id)",
  "subject":   "string",
  "start":     { "dateTime": "string", "timeZone": "string" },
  "end":       { "dateTime": "string", "timeZone": "string" },
  "organizer": "string — organizer email address",
  "joinUrl":   "string — Teams join URL, or empty string",
  "attendees": [
    {
      "emailAddress": { "address": "string", "name": "string" },
      "status":       { "response": "string", "time": "string" },
      "type":         "string — required | optional | resource"
    }
  ]
}
```

---

## `meetings transcript`

### Usage

```
teamscli meetings transcript <chat:chatId> [--vtt] [--json] [--timeout N] [--chrome-profile <dir>] [--profile <name>]
teamscli meetings transcript --recording-url <sharepoint-url> [--vtt] [--json] [--timeout N] [--chrome-profile <dir>]
```

Fetches the full speaker-attributed transcript for a recorded Teams meeting. Provide exactly one recording selector:

- A meeting chat ref (`chat:<chatId>`) selects the latest completed recording found in that chat.
- `--recording-url` selects that exact SharePoint recording. Get the URL from `teamscli meetings recordings <chat-ref> --json`; use this form for older recordings in a recurring meeting chat.

### How it works

1. **Select the recording URL.** With a chat ref, scans the meeting chat for a completed `callRecordingEventMessageDetail` system message (requires `Chat.ReadWrite`). With `--recording-url`, uses the supplied SharePoint URL and skips Graph chat discovery.

2. **Establish a SharePoint session.** Opens the recording URL in headless Chrome using the Chrome profile populated by `teamscli auth login` (`~/.config/teamscli/chrome-profile`). This profile carries the corporate SSO session and AAD cookies, which SharePoint accepts as authentication. No separate login is required.

3. **Resolve the file identity.** Calls `_api/v2.1/shares/u!{base64url(recordingURL)}/driveItem` from within the page (using SP session cookies) to get the `driveId` and `itemId` for the recording file. This works for any SharePoint URL format including short-form share links.

4. **List transcripts.** Calls `_api/v2.1/drives/{driveId}/items/{itemId}/media/transcripts` to get the transcript metadata. Selects the default transcript.

5. **Fetch transcript content.** Calls `_api/v2.1/drives/{driveId}/items/{itemId}/media/transcripts/{txId}/streamContent?format=json` to download the full speaker-attributed JSON transcript in a single request. Returns every utterance for the entire meeting regardless of length.

### Why browser automation

The Microsoft Graph API exposes transcript endpoints (`/me/onlineMeetings/{id}/transcripts`) but they require `OnlineMeetingTranscript.Read.All`, which needs admin consent and is not available in the Microsoft 365 tenant. The SharePoint `_api` endpoints used here only require the user's own SharePoint session — no admin consent, no elevated scopes.

### Requirements

- `teamscli auth login` must have been run at least once (populates `~/.config/teamscli/chrome-profile`)
- The selected recording must have a transcript
- Google Chrome or Chromium must be installed

### Flags

| Flag | Type | Description |
|---|---|---|
| `--recording-url <url>` | string | Transcribe this exact HTTPS SharePoint recording instead of discovering the latest recording from a chat ref |
| `--vtt` | bool | Output raw VTT instead of plain text (unimplemented — `VTT` field is never populated by the browser scrape path; plain text is always returned) |
| `--json` | bool | Emit a single JSON object with topic, recordingUrl, meetingEnd, transcript |
| `--timeout N` | int | Browser timeout in seconds (default: 90) |
| `--chrome-profile <dir>` | string | Override the Chrome user-data-dir (default: `~/.config/teamscli/chrome-profile`) |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

### Output format

#### Plain text

Speaker-labelled paragraphs. Consecutive utterances from the same speaker are merged under one label.

```
=== Meeting Title ===

Meeting ended: 2026-05-07 17:59

Carter, Alex: ...the main concern is latency, not just throughput.
Johansson, Lisa: Right, and when I look at the data, the bottleneck is clearly in the handoff layer.
Carter, Alex: Thanks Lisa, that's a helpful framing.

[exit:0 | 10s]
```

#### JSON mode (`--json`)

```json
{
  "topic":        "string — meeting chat topic, or empty string",
  "recordingUrl": "string — SharePoint recording URL",
  "meetingEnd":   "string — RFC 3339 timestamp from chat discovery; empty with --recording-url",
  "transcript":   "string — plain text with speaker labels, same as default output"
}
```

---

## `meetings recordings`

### Usage

```
teamscli meetings recordings <chat:chatId> [--json] [--profile <name>]
```

Lists all recording URLs found in a meeting chat. Scans the chat history for `callRecordingEventMessageDetail` system messages and surfaces each recording's URL, display name, duration, and timestamp.

No `OnlineMeetings.Read` admin consent is required — only `Chat.ReadWrite` (already granted).

The chat ref comes from `teamscli chats list --type meeting` or from the `→ teamscli meetings transcript` drill-down hint on `teamscli meetings list`.

### Flags

| Flag | Type | Description |
|---|---|---|
| `--json` | bool | Emit NDJSON (one object per recording) |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

### Output format

#### Plain text

One block per recording (numbered when multiple):

```
[1] Meeting Recording.mp4
recorded: 2026-05-22 15:43
duration: PT52M13S
url:      https://contoso-my.sharepoint.com/:v:/p/...

[2] Meeting Recording (2).mp4
recorded: 2026-05-22 16:41
duration: PT08M02S
url:      https://contoso-my.sharepoint.com/:v:/p/...
```

`[N]` prefix is omitted when there is only one recording. `duration` and `displayName` are omitted when not present in the event.

Pass a returned URL to `teamscli meetings transcript --recording-url <url>` to transcribe that exact recording. This avoids the latest-recording selection used by the chat-ref form.

#### JSON mode (`--json`)

One NDJSON object per recording:

```json
{
  "url":         "string — SharePoint recording URL",
  "displayName": "string — e.g. 'Meeting Recording.mp4'",
  "duration":    "string — ISO 8601 duration, e.g. 'PT52M13S'",
  "createdAt":   "string — RFC 3339 timestamp of the recording-complete event"
}
```

---

## Examples

```sh
# List meetings for the next week (default)
teamscli meetings list

# Meetings since Monday
teamscli meetings list --since monday

# Narrow to a specific date range
teamscli meetings list --since 2026-05-20 --before 2026-05-27

# JSON for scripting
teamscli meetings list --json | jq '{subject: .subject, join: .joinUrl}'

# Show full details including attendees
teamscli meetings show AAMkADI2YWYwYWYwLWFm... --json | jq .attendees

# Get the join URL for the next meeting
teamscli meetings list --json | head -1 | jq -r .joinUrl

# Fetch a meeting transcript (chat ID from chats list --type meeting)
teamscli meetings transcript chat:19:meeting_abc123@thread.v2

# Transcript as JSON for downstream processing
teamscli meetings transcript chat:19:meeting_abc123@thread.v2 --json | jq .transcript

# Fetch a specific historical recording from a recurring meeting chat
teamscli meetings transcript --recording-url 'https://contoso-my.sharepoint.com/:v:/p/alice_smith/example' --json
# List all recordings for a meeting chat
teamscli meetings recordings chat:46fe4bf4

# JSON output for scripting
teamscli meetings recordings chat:46fe4bf4 --json | jq -r .url
```

---

## Implementation

- `cmd/meetings.go` — `NewMeetingsCmd`, `newMeetingsListCmd`, `newMeetingsShowCmd`, `newMeetingsTranscriptCmd`, `newMeetingsRecordingsCmd`
- `internal/graph/calendar.go` — `ListCalendarEvents`, `GetCalendarEvent`, `CalendarEvent` struct
- `internal/graph/transcript.go` — `FindMeetingRecordingURL`, `FindAllMeetingRecordings`, `RecordingInfo`, `MeetingRecording`, `ErrNoRecording`
- `internal/graph/meetings.go` — `ParseVTTToText`, `IsVTT` (retained for future use)
- `internal/browser/transcript.go` — `ScrapeTranscript`, SharePoint API fetch logic

---

## Internal: SharePoint transcript API

This section documents the SharePoint REST endpoints used by `meetings transcript`. It is not part of the public command interface.

### Discovery context

The Graph API `OnlineMeetings` transcript endpoints are admin-consent-gated in the Microsoft 365 tenant. The SharePoint Stream video player (accessed via the recording URL) loads the same transcript data via its own REST API, authenticated by the user's SharePoint session cookie (`SPA_RT` + standard SP cookies). These endpoints are accessible to any user who can view the recording — no elevated permissions required.

The endpoints were discovered by intercepting network traffic on `https://contoso-my.sharepoint.com/personal/{upn}/_layouts/15/stream.aspx?id=...` after clicking "Read transcript".

### Auth

All calls use **SharePoint session cookies**, not a Bearer token. The cookies are populated by navigating to any SharePoint URL in a Chrome instance that has the corporate SSO session (i.e. the Chrome profile used by `teamscli auth login`).

The Microsoft Graph access token (audience `00000003-0000-0000-c000-000000000000`) is rejected by SharePoint with `invalidAudienceUri`. Do not attempt to use it as a Bearer token on `_api` paths.

### Endpoint 1: resolve driveId + itemId

```
GET {spOrigin}{sitePath}/_api/v2.1/shares/u!{base64url(recordingURL)}/driveItem
    ?$select=id,parentReference
```

- `spOrigin`: `https://contoso-my.sharepoint.com` (or whatever origin the recording URL is on)
- `sitePath`: `/personal/{upn}` — extracted from `window.location.pathname` after navigation
- `base64url(recordingURL)`: standard base64, then replace `+`→`-`, `/`→`_`, strip `=`
- Accepts any SharePoint URL format: short share links (`/:v:/g/...`), full `stream.aspx` URLs, etc.

**Response:**
```json
{
  "id": "01EXAMPLE9X37Q6GFEP7H48SGP77I44WXS",
  "parentReference": {
    "driveId": "b!ZXhhbXBsZXJlZi1kcml2ZS1pZC1wbGFjZWhvbGRlcg...",
    "siteId":  "11112222-3333-4444-5555-666677778888"
  }
}
```

### Endpoint 2: list transcripts

```
GET {spOrigin}{sitePath}/_api/v2.1/drives/{driveId}/items/{itemId}/media/transcripts
Accept: application/json
```

**Response:**
```json
{
  "value": [
    {
      "id":                 "1bf13196-b99b-5865-c62g-47f31ec5c838",
      "displayName":        "Meeting Title.json",
      "cTag":               "cs:...",
      "size":               210215,
      "languageTag":        "en-US",
      "transcriptType":     "subtitle",
      "isVisible":          true,
      "isAutoGenerated":    false,
      "isDefault":          true,
      "temporaryDownloadUrl": "https://...streamContent?tempauth=...",
      "source":             "microsoft teams"
    }
  ]
}
```

`temporaryDownloadUrl` returns `text/vtt` — the same content but without speaker names, only a numeric speaker index in the cue ID (e.g. `/20-0`). Use `streamContent?format=json` instead (endpoint 3).

### Endpoint 3: fetch transcript content

```
GET {spOrigin}{sitePath}/_api/v2.1/drives/{driveId}/items/{itemId}
    /media/transcripts/{transcriptId}/streamContent?format=json
```

Without `?format=json` the response is `text/vtt`. With it, the response is the full speaker-attributed JSON.

**Response schema** (`$schema: http://stream.office.com/schemas/transcript.json`):
```json
{
  "$schema": "http://stream.office.com/schemas/transcript.json",
  "version": "1.0.0",
  "type": "Transcript",
  "entries": [
    {
      "id":                 "uuid/speakerIndex-segIndex",
      "speechServiceResultId": "hex",
      "text":               "full utterance text (complete sentence, not subtitle fragments)",
      "rawText":            null,
      "speakerId":          "aad-object-id@tenant-id",
      "speakerDisplayName": "Last, First",
      "confidence":         0.909,
      "startOffset":        "00:00:03.2735453",
      "endOffset":          "00:00:21.7935453",
      "hasBeenEdited":      false,
      "roomId":             null,
      "spokenLanguageTag":  "en-us"
    }
  ],
  "events": []
}
```

Each `entry` is one utterance — a complete sentence or breath group, not a subtitle fragment. A 55-minute meeting produces ~389 entries. The response is returned in full in a single HTTP call; there is no pagination.

### `_api_cached` vs `_api`

The page fetches `/_api_cached/v2.1/...` (CDN-signed URLs with `P1`/`P2`/`P3`/`P4` HMAC params). These are time-limited (expire within minutes) and return 403 after expiry. Always use the `/_api/` (non-cached) path which is authenticated by cookies and has no expiry.

### Puppeteer integration pattern

For other tools using Puppeteer with the same Chrome profile:

```typescript
const transcript = await page.evaluate(async (recordingURL: string) => {
  const loc = new URL(window.location.href);
  const m = loc.pathname.match(/^(\/personal\/[^\/]+)/);
  if (!m) throw new Error('not a personal SharePoint URL: ' + loc.pathname);
  const sitePath = m[1];

  // Resolve driveId + itemId from any SP recording URL
  const b64 = btoa(recordingURL).replace(/\+/g, '-').replace(/\//g, '_').replace(/=/g, '');
  const item = await fetch(
    `${loc.origin}${sitePath}/_api/v2.1/shares/u!${b64}/driveItem?$select=id,parentReference`
  ).then(r => r.json());

  const base = `${loc.origin}${sitePath}/_api/v2.1/drives/${item.parentReference.driveId}/items/${item.id}`;

  // List transcripts, pick the default
  const list = await fetch(`${base}/media/transcripts`, {
    headers: { Accept: 'application/json' }
  }).then(r => r.json());
  if (!list.value?.length) return null;
  const tx = list.value.find((t: any) => t.isDefault) || list.value[0];

  // Fetch full speaker-attributed JSON (single request, no pagination)
  return fetch(`${base}/media/transcripts/${tx.id}/streamContent?format=json`).then(r => r.text());
}, recordingURL);

// transcript is the raw JSON string
const { entries } = JSON.parse(transcript);
// entries[i].speakerDisplayName — "Last, First"
// entries[i].text               — full utterance
// entries[i].startOffset        — "00:00:03.2735453"
// entries[i].endOffset          — "00:00:21.7935453"
```

The page must be navigated to the recording URL first so the SharePoint session cookies are active. `waitUntil: 'domcontentloaded'` is sufficient; the API calls do not depend on the player app having fully hydrated.
