# meetings

Browse Teams meetings sourced from your Outlook calendar and fetch transcripts via the Graph transcript API, with a SharePoint/browser fallback for tenants without transcript consent.

## Subcommands

| Subcommand | Description |
|---|---|
| `meetings list` | List upcoming/recent Teams meetings from your calendar |
| `meetings show <eventId>` | Show full details for one meeting (alias for `calendar show`) |
| `meetings transcript <ref>` | Fetch a transcript via Graph or the SharePoint browser fallback (latest or `--recording-url` selected recording) |
| `meetings transcripts <ref>` | List the transcripts attached to a meeting (Graph) |
| `meetings acquire-transcripts` | Download every transcript in a date range (Graph) |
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
teamscli meetings transcript <ref> [--source auto|graph|browser] [--id <transcriptId>] [--date YYYY-MM-DD] [--vtt] [--json] [--out <path>] [--profile <name>]
teamscli meetings transcript --recording-url <sharepoint-url> [--json] [--out <path>] [--timeout N] [--chrome-profile <dir>]
```

Fetches a speaker-attributed Teams meeting transcript. The ref determines which backend can serve it. Alternatively, `--recording-url` selects an exact SharePoint recording and uses the browser path; get the URL from `teamscli meetings recordings <chat-ref> --json` and use this form for older recordings in a recurring meeting chat.

| Ref | `--source auto` | Graph path | Browser path |
|---|---|---|---|
| `transcript:<meetingId>:<transcriptId>` | Graph if the transcript scope is present, otherwise an error | Direct download | Not available |
| `event:<eventId>` | Graph if both scopes are present, otherwise browser | Load event → join URL → resolve → list → date-filter → download | Load event → join URL → chat ID → scrape the recording |
| `meeting:<join-url>` | Graph if both scopes are present, otherwise browser | Resolve → list → select → download | Derive chat ID → scrape the recording |
| `meeting:<onlineMeetingId>` | Graph if the transcript scope is present, otherwise an error | List → select → download | Not available |
| `meeting:<eventId>` (short ID resolved from the cache) | Same as `event:` | Load event → join URL → … | Load event → join URL → chat ID → scrape |

Graph online meeting IDs start with `MSo` (base64 of `1*<organizer>*…`). A
`meeting:` value that does not start with `MSo` is treated as a calendar event
ID, which covers both `AAMk…` and `AQMk…` tenants.
| `chat:<chatId>` | Browser | Not supported (a chat has no join URL) | Existing recording scrape |

### Source selection

Transcript scopes are **opt-in**. The default OAuth request does not include
`OnlineMeetings.Read` or `OnlineMeetingTranscript.Read.All`; users without
admin consent can log in normally and the command falls back to the browser
path automatically.

- `--source auto` (default): decode the access token's granted scopes. Use
  Graph when the scopes required by the ref are present; otherwise use the
  browser path when one exists. A fallback adds a `note:` line as the last
  line of plain output, or a `note` field in `--json` mode. If the browser
  path then fails, the note is prefixed to the error.
- `--source graph`: force Graph. If the scopes are missing or Graph denies
  access, return a corrective error instead of launching Chrome.
- `--source browser`: force the headless-Chrome/SharePoint path.

Fallback is attempted for permission/consent failures (HTTP 403) and for a
meeting that Graph cannot find (HTTP 404 or `ErrOnlineMeetingNotFound`). It is
not attempted for 401, 429, or 5xx responses. No-transcript results are not
retried on the browser path: if Graph reports no transcripts, SharePoint has
none either.

### Graph path

1. Resolve the online meeting from the ref (`event:` → calendar event;
   `meeting:` join URL → `/me/onlineMeetings?$filter=JoinWebUrl eq '…'`).
2. `GET /me/onlineMeetings/{meetingId}/transcripts?$select=id,createdDateTime`.
3. Select the transcript (`--id`, `--date`, or the event occurrence date;
   newest wins).
4. `GET /me/onlineMeetings/{meetingId}/transcripts/{transcriptId}/content?$format=text/vtt`.
5. Convert the VTT to `Speaker: text` unless `--vtt` is passed.

Requires `OnlineMeetings.Read` (for `event:`/join-URL resolution) and
`OnlineMeetingTranscript.Read.All` in `TEAMSCLI_SCOPES`, with admin consent.
See [auth.md](auth.md) for the app-registration and tenant requirements.

### Browser path

1. Select the recording URL from the meeting chat's completed
   `callRecordingEventMessageDetail` system messages (`Chat.ReadWrite`):
   - `event:` refs: the newest recording posted between the occurrence's start
     and 6 hours after its end. If there is none, the command fails; it never
     returns another occurrence's recording.
   - `--date`: the newest recording posted on that UTC date (overrides the
     event window).
   - `chat:` and join-URL refs without `--date`: the newest recording.
   - `--recording-url`: the supplied SharePoint URL; chat discovery is skipped.
2. Open the recording URL in headless Chrome using the profile populated by
   `teamscli auth login`.
3. Resolve the SharePoint file, list transcripts, select the default
   transcript, and download the speaker-attributed JSON from
   `streamContent?format=json`.

Use this path for `chat:` refs, `--recording-url`, and tenants where Graph
transcript access is not consented or is disabled by an administrator.

Requirements:

- `teamscli auth login` must have been run at least once (populates
  `~/.config/teamscli/chrome-profile`).
- The selected recording must have a transcript.
- Google Chrome or Chromium must be installed.

### Flags

| Flag | Type | Description |
|---|---|---|
| `--source` | string | `auto` (default), `graph`, or `browser` |
| `--id <transcriptId>` | string | Select a specific transcript when a meeting has several (Graph path only) |
| `--date YYYY-MM-DD` | string | Select the transcript (Graph) or recording (browser) created on this UTC date; defaults to the event's occurrence for `event:` refs |
| `--recording-url <url>` | string | Transcribe this exact HTTPS SharePoint recording instead of discovering the latest recording from a chat ref (browser source) |
| `--vtt` | bool | Output raw VTT (Graph path only; the browser path errors instead of silently returning plain text) |
| `--json` | bool | Emit one JSON object (schema below) |
| `--out <path>` | string | Write the payload to `path`, or into it when it is a directory (existing, or ending in `/`) using `<date>-<subject>-<id>.txt|.vtt`; `0600`, refuses to overwrite. The path is validated before any network or browser work |
| `--timeout N` | int | Browser timeout in seconds (default: 90) |
| `--chrome-profile <dir>` | string | Override the Chrome user-data-dir (browser source; default: `~/.config/teamscli/chrome-profile`) |
| `--no-headless` | bool | Open a visible Chrome window (browser source; for SSO debugging) |
| `--profile <name>` | string | Credential profile (default: the configured default profile) |

### Output format

#### Plain text

```
=== Weekly Engineering Sync ===

Meeting ended: 2026-11-05 15:00

Alice Smith: The main concern is latency, not just throughput.
Bob Jones: Right, and the bottleneck is in the handoff layer.
Alice Smith: That matches what I saw.
```

#### JSON mode (`--json`)

Without `--vtt`:

```json
{
  "topic":           "string — calendar subject or meeting chat topic",
  "recordingUrl":    "string — SharePoint recording URL (browser path only)",
  "meetingEnd":      "string — RFC 3339 timestamp from chat discovery; empty with --recording-url",
  "source":          "graph | browser",
  "meetingId":       "string — online meeting ID (Graph path only)",
  "transcriptId":    "string — transcript ID (Graph path only)",
  "createdDateTime": "string — RFC 3339 timestamp (Graph path only)",
  "transcript":      "string — plain text with speaker labels",
  "note":            "string — present only when the source fell back"
}
```

With `--vtt`, the object contains `vtt` instead of `transcript`.

With `--out`, a `path` field is added and the payload is written to that file.


---

## `meetings transcripts`

### Usage

```
teamscli meetings transcripts <ref> [--date YYYY-MM-DD] [--limit N] [--json] [--profile <name>]
```

Lists the transcripts attached to a meeting using the Graph transcript API.
Graph-only: there is no browser equivalent for transcript metadata. The ref can
be an `event:`, `meeting:` (join URL or online meeting ID), or `transcript:`
ref.

Requires `OnlineMeetings.Read` (for event/join-URL resolution) and
`OnlineMeetingTranscript.Read.All` in `TEAMSCLI_SCOPES`.

### Flags

| Flag | Type | Description |
|---|---|---|
| `--date YYYY-MM-DD` | string | Keep only transcripts created on this UTC date |
| `--limit N` | int | Maximum transcripts to list (default: all) |
| `--json` | bool | Emit NDJSON, one object per transcript |
| `--profile <name>` | string | Credential profile |

### Output format

#### Plain text

```
2026-11-05 14:03  transcript:<meeting-id>:<transcript-id>
    → teamscli meetings transcript transcript:<meeting-id>:<transcript-id>
```

#### JSON mode (`--json`)

One object per line:

```json
{"meetingId":"<online-meeting-id>","id":"<transcript-id>","createdDateTime":"2026-11-05T13:03:21Z","ref":"transcript:<meeting-id>:<transcript-id>"}
```

---

## `meetings acquire-transcripts`

### Usage

```
teamscli meetings acquire-transcripts --since <date> [--before <date>] --out <dir> [flags]
```

Downloads every available transcript in an inclusive UTC date range, up to 31
days. This command has no browser fallback: it requires
`OnlineMeetings.Read` and `OnlineMeetingTranscript.Read.All`.

### How it works

For each UTC day in the range:

1. `GET /me/calendarView` for that day.
2. Keep events where `isOnlineMeeting=true`, not cancelled, and a join URL is
   present.
3. Resolve the join URL to an online meeting ID.
4. List the meeting's transcripts.
5. Keep only transcripts whose `createdDateTime` UTC date matches the day.
   This prevents a recurring meeting from yielding a different occurrence.
6. Download the VTT and, optionally, convert it to speaker-labelled text.

Requests are sequential. Throttling (`429`) and transient `5xx` responses are
retried up to three times. A tenant-wide transcript disablement or a `401`
aborts the run; a per-meeting `403`/`404` warns and continues.

### Flags

| Flag | Type | Description |
|---|---|---|
| `--since <date>` | string | Inclusive UTC start date (required) |
| `--before <date>` | string | Inclusive UTC end date (default: `--since`) |
| `--out <dir>` | string | Output directory (required) |
| `--format vtt\|txt\|both` | string | Output format (default: `both`) |
| `--force` | bool | Re-download and overwrite manifest-tracked files |
| `--dry-run` | bool | List what would be downloaded without writing |
| `--limit N` | int | Max calendar events to inspect per day (default: 100) |
| `--json` | bool | Emit NDJSON outcome records |
| `--profile <name>` | string | Credential profile |

Dates accept the same forms as the other commands: `YYYY-MM-DD`, `today`,
`yesterday`, `7d`, a weekday name, etc.

### Files and idempotence

```
<out>/
├── .transcript_manifest.json
├── 2026-11-05-weekly-engineering-sync-a1b2c3d4.vtt
└── 2026-11-05-weekly-engineering-sync-a1b2c3d4.txt
```

- Filenames are `YYYY-MM-DD-<subject-slug>-<8hex>.<ext>`; the 8-hex token is
  derived from the transcript ID.
- Files are written with `0600` permissions.
- `.transcript_manifest.json` stores one entry per `meetingId:transcriptId`
  with SHA-256 hashes for the raw VTT and cleaned text.
- Re-running skips entries whose files still match their hashes.
- Missing files are re-downloaded. A hash mismatch is a fatal error and is
  never treated as valid evidence.
- An existing file that is not tracked by the manifest is never overwritten
  unless `--force` is passed.

### Output format

Plain:

```
[OK] Downloaded 2026-11-05-weekly-engineering-sync-a1b2c3d4
[SKIP] Weekly Engineering Sync  <transcript-id>
```

Warnings go to stderr in plain mode. In `--json` mode, one NDJSON record per
outcome is written to stdout:

```json
{"status":"downloaded","meetingId":"…","transcriptId":"…","subject":"Weekly Engineering Sync","createdDateTime":"…","vttFile":"…","txtFile":"…"}
{"status":"skipped","meetingId":"…","transcriptId":"…","reason":"already in manifest"}
{"status":"warning","subject":"…","reason":"…"}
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

# Fetch a transcript via Graph (event ref from meetings list --json)
teamscli meetings transcript event:AAMkADI2YWYwYWYwLWFm...

# Fetch a transcript via the browser fallback (chat ref)
teamscli meetings transcript chat:19:meeting_abc123@thread.v2

# Transcript as JSON for downstream processing
teamscli meetings transcript chat:19:meeting_abc123@thread.v2 --json | jq .transcript

# Fetch a specific historical recording from a recurring meeting chat
teamscli meetings transcript --recording-url 'https://contoso-my.sharepoint.com/:v:/p/alice_smith/example' --json

# List available transcripts for a meeting
teamscli meetings transcripts event:AAMkADI2YWYwYWYwLWFm...

# Download one transcript as JSON
teamscli meetings transcript transcript:<meeting-id>:<transcript-id> --json | jq .transcript

# Acquire every transcript for a week
teamscli meetings acquire-transcripts --since 2026-11-01 --before 2026-11-07 --out ~/meeting-transcripts
# List all recordings for a meeting chat
teamscli meetings recordings chat:46fe4bf4

# JSON output for scripting
teamscli meetings recordings chat:46fe4bf4 --json | jq -r .url
```

---

## Implementation

- `cmd/meetings.go` — `NewMeetingsCmd`, `newMeetingsListCmd`, `newMeetingsShowCmd`, `newMeetingsTranscriptCmd`, `newMeetingsTranscriptsCmd`, `newMeetingAcquireTranscriptsCmd`, `newMeetingsRecordingsCmd`
- `cmd/transcripts.go` — ref classification, scope-aware source selection, Graph/browser fetch, rendering
- `cmd/transcripts_acquire.go` — date-range acquisition, manifest, safe file writes
- `internal/graph/calendar.go` — `ListCalendarEvents`, `GetCalendarEvent`, `CalendarEvent` struct
- `internal/graph/transcripts.go` — `ResolveOnlineMeetingID`, `ListMeetingTranscripts`, `GetTranscriptVTT`, `JoinWebURLFilter`
- `internal/graph/transcript.go` — `FindMeetingRecordingURL`, `FindAllMeetingRecordings`, `RecordingInfo`, `MeetingRecording`, `ErrNoRecording`
- `internal/graph/meetings.go` — `ParseVTTToText`, `IsVTT`
- `internal/browser/transcript.go` — `ScrapeTranscript`, SharePoint API fetch logic

---

## Internal: SharePoint transcript API

This section documents the SharePoint REST endpoints used by the browser
fallback of `meetings transcript`. It is not part of the public command
interface and is only used for `chat:` refs or when Graph transcript access is
not granted.

### Discovery context

The Graph API `OnlineMeetings` transcript endpoints require
`OnlineMeetingTranscript.Read.All` and tenant admin consent. When that consent
is unavailable, the SharePoint Stream video player (accessed via the recording
URL) loads the same transcript data via its own REST API, authenticated by the
user's SharePoint session cookie (`SPA_RT` + standard SP cookies). These
endpoints are accessible to any user who can view the recording — no elevated
permissions required.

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
