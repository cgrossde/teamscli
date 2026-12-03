# Plan: Graph-native Teams transcript acquisition

**Status:** proposed
**Date:** 2026-12-03
**Scope:** `teamscli` (Go). One new plan file; no source changes yet.
**Reference implementations inspected:**

- `/Users/m276304/Git/teams-transcript-acquirer/acquire-teams-transcripts.py` (Python, delegates to `m365`)
- `@pnp/cli-microsoft365` v11.11.0, locally installed at
  `/opt/homebrew/lib/node_modules/@pnp/cli-microsoft365`
  - `dist/m365/teams/commands/meeting/meeting-transcript-list.js`
  - `dist/m365/teams/commands/meeting/meeting-transcript-get.js`
- Graph docs for `callTranscript`, `onlineMeeting: list transcripts`, and
  `onlineMeeting: get` (v1.0).

---

## 0. Short answer: is this already implemented in teamscli?

**No.** teamscli has a transcript command, but it uses a different mechanism.

| | teamscli today | transcript-acquirer / m365 CLI |
|---|---|---|
| Transport | Headless Chrome + SharePoint REST `_api` | Microsoft Graph REST |
| Auth | SharePoint session cookies from the Chrome profile | Graph delegated bearer token |
| Meeting lookup | Scans the meeting chat for `callRecordingEventMessageDetail`, takes the SharePoint recording URL | `/me/calendarView` → `/me/onlineMeetings?$filter=JoinWebUrl eq '…'` |
| Transcript list | SharePoint `_api/v2.1/drives/…/media/transcripts` | `GET /me/onlineMeetings/{meetingId}/transcripts` |
| Transcript content | SharePoint `streamContent?format=json` (speaker-attributed JSON) | `GET …/transcripts/{id}/content?$format=text/vtt` (WebVTT) |
| Permissions | `Chat.ReadWrite` + user's SharePoint session | `OnlineMeetings.Read` + `OnlineMeetingTranscript.Read.All` |
| Dependency | Chrome/Chromium | None (m365 CLI is only the reference client) |

Evidence in the repo:

- `internal/graph/meetings.go:1-13` explicitly says the `/me/onlineMeetings`
  transcript functions were removed because of admin-consent requirements.
- `cmd/meetings.go:267-396` implements `meetings transcript` via
  `graph.FindMeetingRecordingURL` plus `browser.ScrapeTranscript`.
- `docs/meetings.md:147-149` documents the browser workaround and the missing
  `OnlineMeetingTranscript.Read.All` consent.
- `internal/graph/auth.go:26` default scopes **do not** include
  `OnlineMeetings.Read` or `OnlineMeetingTranscript.Read.All`.
- `internal/graph/refs.go:235-241` already parses
  `transcript:<meetingId>:<transcriptId>`, but `cmd/read.go:58-83` has no
  `RefTranscript` case. The ref grammar exists; the execution path does not.

So the work is to add the Graph path, not to port something that is already
present.

---

## 1. What the M365 CLI actually does

`m365` is a thin wrapper over the Graph transcript API. There is no hidden
SharePoint or browser logic in the transcript commands.

### 1.1 Resolve the online meeting from a calendar event

The Python acquirer does this itself with `m365 request`:

```text
GET https://graph.microsoft.com/v1.0/me/calendarView
    ?startDateTime=YYYY-MM-DDT00:00:00Z
    &endDateTime=YYYY-MM-DD+1T00:00:00Z
    &$select=subject,start,end,organizer,attendees,isOnlineMeeting,onlineMeeting
    &$top=100
```

For each event with `isOnlineMeeting=true`, it resolves the online meeting:

```text
GET https://graph.microsoft.com/v1.0/me/onlineMeetings
    ?$filter=JoinWebUrl eq '{joinWebUrl}'
```

`JoinWebUrl` matching is encoding-sensitive. The Python implementation
(`build_join_url_filter_url`, lines 347-354) documents the required transform:

1. URL-decode the calendar's join URL.
2. Percent-encode it again with an empty safe set.
3. Build `JoinWebUrl eq '{encoded}'`.
4. Percent-encode that whole filter expression again, leaving `=` and `'`
   unescaped.

That double encoding is a Graph quirk and must be reproduced exactly.

### 1.2 List transcripts

`meeting-transcript-list.js` calls:

```text
GET {graph}/{version}/me/onlineMeetings/{meetingId}/transcripts
```

and follows `@odata.nextLink` via `odata.getAllItems`. The command defaults to
the properties `id` and `createdDateTime`.

The Python acquirer calls the same path with
`$select=id,createdDateTime` (line 357-361).

### 1.3 Download the VTT

`meeting-transcript-get.js` calls:

```text
GET {graph}/{version}/me/onlineMeetings/{meetingId}/transcripts/{transcriptId}/content
    ?$format=text/vtt
```

It requests a stream and writes it to `--outputFile`. Without `--outputFile`,
it logs the JSON metadata. The content is speaker-attributed WebVTT:

```vtt
WEBVTT

00:00:16.246 --> 00:00:17.726
<v Speaker Name>This is a transcript test.</v>
```

The Python acquirer shells out to this exact m365 command
(`publish_downloaded_vtt`, lines 1290-1346), then parses/normalises the VTT
locally.

### 1.4 Version note

m365 v11.11.0 uses `beta` for both list and content. Microsoft Graph now
documents both operations in **v1.0**; v1.0 also supports selecting
`text/vtt` with either `$format` or the `Accept` header. This plan targets
v1.0. If a tenant only works on beta, that is a Microsoft-side gap; do not add
a beta dependency pre-emptively.

### 1.5 Permissions and tenant settings

| Operation | Delegated permission |
|---|---|
| `GET /me/onlineMeetings?$filter=JoinWebUrl …` | `OnlineMeetings.Read` |
| `GET /me/onlineMeetings/{id}/transcripts` | `OnlineMeetingTranscript.Read.All` |
| `GET …/transcripts/{id}/content` | `OnlineMeetingTranscript.Read.All` |

Tenant admin requirements:

- Admin consent for `OnlineMeetingTranscript.Read.All` (normally required).
- Teams admin center must allow **Graph API access to transcripts**. If it is
  off, every request returns `403` with
  `innerError.code = GraphAccessToTranscriptsDisabled`; no client-side
  workaround exists.
- If speaker attribution is disabled, a request for `text/vtt` returns `403`
  with `innerError.code = SpeakerAttributionNotAllowed`. Retry with
  `Accept: application/vnd.microsoft.graph.transcript+text` to get an
  unattributed transcript.

### 1.6 Why m365 works with the same app ID but teamscli may not

m365 authenticates with `scope={resource}/.default` (see
`dist/Auth.js:324,339,351,…`). That asks AAD for **all delegated permissions
already consented on the app registration**. teamscli requests an explicit
scope list (`TEAMSCLI_SCOPES`, defaulting to
`internal/graph/auth.go:26`), so it only receives the scopes it names.

If the same app registration is used for both tools, the transcript
permissions may already be consented. teamscli still has to name them
explicitly and re-authenticate. This is a configuration gap, not a code gap in
the app registration.

---

## 2. Goal

Add a first-class Graph path to teamscli that:

1. Lists transcripts for a meeting.
2. Downloads one transcript as WebVTT (and optionally plain text).
3. Optionally acquires all transcripts in a date range, mirroring the Python
   utility's calendar-driven workflow.
4. Keeps the existing headless-Chrome path as an automatic fallback for users
   without Graph transcript scopes/consent (with a stderr note), and as an
   explicit `--source browser` override.
5. Uses the existing PKCE/keychain auth; no `m365`, Node, or second login.

---

## 3. Design principles

- **Delegated Graph only.** No application permissions, no client secrets.
- **Automatic, scope-aware source selection.** Transcript scopes are never in
  the compiled-in defaults, so users without admin consent can still log in:
  the OAuth handshake only requests what `TEAMSCLI_SCOPES` names. With
  `--source auto` (the default), the command inspects the access token's
  granted scopes: if the scopes required for the chosen ref are present it uses
  Graph; if they are absent it uses the browser path when the ref supports it.
  The fallback is automatic but **not silent** — it prints a one-line note to
  stderr so callers can tell which backend ran. `--source graph` forces Graph
  and returns a corrective error instead of falling back. `--source browser`
  forces Chrome.
- **Layer 1 / Layer 2 unchanged.** Execution code returns `(string, error)` and
  writes only to `c.OutOrStdout()`. The presenter still adds `[exit:N | Xms]`.
  File output via `--out` follows the existing `read blob:` precedent
  (`cmd/blobs.go`): the command writes the file and prints a one-line record.
- **Least privilege.** Do not add transcript scopes to the compiled-in
  defaults. Users opt in through `TEAMSCLI_SCOPES` on their own app
  registration.
- **No new dependencies.** Use `net/http`, `encoding/json`, `net/url`, and the
  existing `graph.Client`.
- **Privacy.** No real tenant IDs, app IDs, user names, chat IDs, meeting IDs,
  or URLs in code, tests, docs, or examples. Use `Contoso`,
  `alice.smith@contoso.com`, `19:aaaabbbb-…`, `11112222-…` placeholders.

---

## 4. Prerequisites and verification (do this before coding)

### 4.1 Operator checklist

1. **Confirm the app registration has the permissions.**
   Entra ID → App registrations → *the app used by `TEAMSCLI_CLIENT_ID`* →
   API permissions. Delegated Microsoft Graph permissions must include:
   - `OnlineMeetings.Read`
   - `OnlineMeetingTranscript.Read.All`
   - plus the existing `Mail.Read`, `Chat.ReadWrite`, `Calendars.Read`,
     `User.Read`, etc.
   Admin consent must be **Granted** for the transcript permissions.

2. **Confirm the redirect URI.** The app must allow
   `http://localhost:3199` as a public-client redirect URI, because
   `internal/graph/auth.go:95-99` hardcodes that port. If the app currently
   only has m365's redirect URI, add `http://localhost:3199` (or make the
   callback configurable — see §11, optional).

3. **Set the environment for teamscli.** `TEAMSCLI_SCOPES` is a complete
   replacement, not an addition:

   ```sh
   export TEAMSCLI_CLIENT_ID='<same-app-id-as-m365>'
   export TEAMSCLI_TENANT_ID='<tenant-id>'
   export TEAMSCLI_SCOPES='Mail.Read Chat.ReadWrite Calendars.Read User.Read User.ReadBasic.All ChatMessage.Send ChannelMessage.Send Team.ReadBasic.All Channel.ReadBasic.All OnlineMeetings.Read OnlineMeetingTranscript.Read.All offline_access'
   ```

   Alternative: use `https://graph.microsoft.com/.default offline_access` to
   mirror m365's request. This is simpler but requests every consented
   permission on the app, including write scopes; prefer the explicit list.

   **Users without admin consent must omit the two transcript scopes:**

   ```sh
   export TEAMSCLI_SCOPES='Mail.Read Chat.ReadWrite Calendars.Read User.Read User.ReadBasic.All ChatMessage.Send ChannelMessage.Send Team.ReadBasic.All Channel.ReadBasic.All offline_access'
   ```

   Login succeeds because the handshake never asks for an unconsented
   permission. `teamscli meetings transcript <event-or-chat-ref>` then selects
   the browser path automatically (see §5.2.1). Nothing else changes for these
   users.

4. **Re-authenticate.** A cached access token remains valid for up to an hour
   and does not gain new scopes. Changing `TEAMSCLI_SCOPES` requires:

   ```sh
   teamscli auth logout --profile <profile>
   teamscli auth login  --profile <profile>
   ```

   Do not rely on `auth refresh` alone; consent for a new scope can require the
   browser round-trip.

   If `auth login` fails with `consent_required` / `AADSTS65001`, the app or
   tenant does not grant the transcript scopes. Remove them from
   `TEAMSCLI_SCOPES`, log in again, and use the automatic browser fallback
   (or ask an admin to grant consent). The CLI must remain usable without the
   scopes.

5. **Probe with m365 before writing Go.** Using the same app/tenant:

   ```sh
   m365 request --url "https://graph.microsoft.com/v1.0/me/onlineMeetings?\$filter=JoinWebUrl%20eq%20'<encoded-join-url>'" --method get --output json
   m365 teams meeting transcript list --meetingId <online-meeting-id>
   m365 teams meeting transcript get --meetingId <online-meeting-id> --id <transcript-id> --outputFile /tmp/probe.vtt
   ```

   - Success proves consent + tenant setting.
   - `403 GraphAccessToTranscriptsDisabled` means the tenant setting is off;
     stop and use the browser path until an admin enables it.
   - `403` on the list but success on m365 would indicate a scope mismatch
     between the two clients.

### 4.2 Expected failure modes

| Status | `innerError.code` | Meaning | Action |
|---|---|---|---|
| 401 | — | Token expired/invalid | `teamscli auth login` |
| 403 | `GraphAccessToTranscriptsDisabled` | Admin disabled Graph transcript access | No workaround; use `--source browser` or ask admin |
| 403 | `SpeakerAttributionNotAllowed` | Speaker attribution disabled | Retry with unattributed `Accept` header |
| 403 | — | Missing consent/scope | Check `TEAMSCLI_SCOPES`, re-login, verify Entra consent |
| 404 | — | Meeting/transcript not found, expired, or wrong meeting ID | Re-list; check ref |
| 429 | — | Throttled | Retry with `Retry-After` backoff |

---

## 5. Proposed command surface

Keep everything under `meetings` to avoid churn and preserve the existing
`meetings transcript <chat:…>` workflow.

### 5.1 `meetings transcripts <ref>` — list

```sh
teamscli meetings transcripts event:<eventId>
teamscli meetings transcripts meeting:<join-url>
teamscli meetings transcripts meeting:<online-meeting-id>
teamscli meetings transcripts transcript:<meetingId>:<transcriptId>
```

- Resolves the meeting, lists transcripts, prints one block per transcript.
- Graph-only. If the call is denied, the error tells the caller to use
  `meetings transcript chat:<chatId>` for the browser path.
- Flags: `--profile`, `--json`, `--date YYYY-MM-DD` (filter by
  `createdDateTime` UTC date), `--limit N`.

Plain output:

```text
2026-11-05 14:03  Transcript 1
    ref: transcript:<online-meeting-id>:<transcript-id>
    → teamscli meetings transcript transcript:<online-meeting-id>:<transcript-id>
```

JSON (NDJSON, one object per transcript):

```json
{"meetingId":"<online-meeting-id>","id":"<transcript-id>","createdDateTime":"2026-11-05T13:03:21Z","ref":"transcript:<online-meeting-id>:<transcript-id>"}
```

### 5.2 `meetings transcript <ref>` — fetch one (extend the existing command)

Keep the existing name and chat behavior. The default `--source auto` is
scope-aware.

#### 5.2.1 Automatic source selection

`auto` decodes the access token's `scp` claim (space-separated; no signature
verification needed) and checks the scopes required by the chosen ref:

| Ref / operation | Required scopes | `auto` when scopes are absent |
|---|---|---|
| `transcript:<mid>:<tid>` | `OnlineMeetingTranscript.Read.All` | No browser equivalent; corrective error points at `event:`/`chat:` |
| `meeting:<online-meeting-id>` | `OnlineMeetingTranscript.Read.All` | No browser equivalent; corrective error |
| `event:<eventId>` | `OnlineMeetings.Read` + `OnlineMeetingTranscript.Read.All` | Browser: derive chat ID from the join URL |
| `meeting:<join-url>` | `OnlineMeetings.Read` + `OnlineMeetingTranscript.Read.All` | Browser: derive chat ID from the join URL |
| `chat:<chatId>` | none | Browser always |

- The scope check is a preflight. It avoids a guaranteed 403 and a slow Graph
  round-trip, and it is what lets a user without admin consent use the same
  command without changing flags.
- If the scopes are present but Graph still returns a consent-related 403
  (`GraphAccessToTranscriptsDisabled`, missing consent), `auto` falls back to
  the browser path for refs that support it and prints a note. It does **not**
  fall back on 401, 404, 429, or 5xx.
- Forced modes: `--source graph` returns the missing-scope guidance instead of
  falling back; `--source browser` ignores scopes.
- The fallback notice goes to stderr, never stdout, so `--json` remains
  parseable:

  ```text
  note: transcript scopes not granted; using browser source
  ```

Ref routing:

| Ref | `auto` | Graph path | Browser path |
|---|---|---|---|
| `transcript:<meetingId>:<transcriptId>` | Graph if scope, else error | Direct content download | Unsupported |
| `meeting:<join-url>` / meetup-join deeplink | Graph if scopes, else browser | Resolve → list → select → download | Derive chat ID → existing scrape |
| `meeting:<online-meeting-id>` | Graph if scope, else error | List → select → download | Unsupported |
| `event:<eventId>` | Graph if scopes, else browser | Load event → join URL → resolve → list → date-filter → download | Load event → join URL → chat ID → existing scrape |
| `chat:<chatId>` | Browser | Corrective error: chat refs have no join URL | Existing behavior (unchanged default) |

New flags:

| Flag | Default | Description |
|---|---|---|
| `--source auto\|graph\|browser` | `auto` | `auto` uses Graph when the token has the required scopes, otherwise the browser path; `graph` forces Graph; `browser` forces Chrome |
| `--id <transcriptId>` | — | Select a specific transcript when several exist |
| `--date YYYY-MM-DD` | event start date (UTC) for `event:` refs | Filter transcripts by `createdDateTime` UTC date |
| `--out <path>` | stdout | Write the payload to a file instead of stdout |
| `--vtt` | false | Emit raw VTT (works on the Graph path) |
| `--json` | false | NDJSON record; see §7 |
| `--profile` | resolved default | Credential profile |
| `--timeout`, `--chrome-profile`, `--no-headless` | existing | Browser path only |

Selection rules for `event:` refs:

1. `--id` matches exactly.
2. Otherwise filter by the event's start date in UTC (`createdDateTime[:10]`),
   matching the Python acquirer's behaviour. This prevents a recurring series
   from returning a later occurrence.
3. If several match, pick the newest; if none, return
   `no transcript for this meeting on YYYY-MM-DD — run: teamscli meetings transcripts <ref>`.
4. For `meeting:`/`transcript:` refs with no date, pick the newest and include
   `createdDateTime` in the output so the caller can verify.

### 5.3 `meetings acquire-transcripts` — bulk (phase 2)

Mirrors the Python acquirer's date-range workflow without chat evidence.

```sh
teamscli meetings acquire-transcripts \
  --since 2026-11-01 --before 2026-11-07 \
  --out ~/meeting-transcripts
```

- Inclusive UTC day range, max 31 days (same bound as the Python utility).
- Per day: `/me/calendarView` → online meetings only, not cancelled → resolve
  join URL → list transcripts → keep those whose `createdDateTime` UTC date is
  that day → download.
- Flags: `--out` (required), `--format vtt|txt|both` (default `both`),
  `--force`, `--dry-run`, `--limit`, `--include-chat` (optional, phase 3),
  `--profile`, `--json`.
- Idempotent manifest (see §8.2). Re-runs skip already-downloaded transcripts.
- Sequential requests; no concurrency. Retry `429`/`503` with backoff.

---

## 6. Internal design

### 6.1 New file: `internal/graph/transcripts.go`

```go
package graph

type Transcript struct {
    ID                   string `json:"id"`
    MeetingID            string `json:"meetingId,omitempty"`
    CreatedDateTime      string `json:"createdDateTime"`
    TranscriptContentURL string `json:"transcriptContentUrl,omitempty"`
}

var (
    ErrOnlineMeetingNotFound = errors.New("online meeting not found for join URL")
    ErrNoTranscripts         = errors.New("no transcripts found for this meeting")
)

// ResolveOnlineMeetingID maps a Teams join URL to its opaque online meeting ID.
func ResolveOnlineMeetingID(ctx context.Context, c *Client, joinURL string) (string, error)

// ListMeetingTranscripts lists the transcripts attached to an online meeting.
func ListMeetingTranscripts(ctx context.Context, c *Client, meetingID string) ([]Transcript, error)

// GetTranscriptVTT downloads the speaker-attributed WebVTT content.
func GetTranscriptVTT(ctx context.Context, c *Client, meetingID, transcriptID string) ([]byte, error)
```

Implementation notes:

- `ResolveOnlineMeetingID`:
  - Build the filter with a dedicated `joinWebURLFilter(joinURL string) string`
    helper reproducing the Python double-encoding.
  - `GET /me/onlineMeetings?$filter=…` through `c.GetAll`.
  - Decode `[]struct{ ID string }`; return `ErrOnlineMeetingNotFound` when
    empty.
  - Wrap 403/404 with corrective guidance (scopes, admin consent, tenant
    setting).
- `ListMeetingTranscripts`:
  - `path := fmt.Sprintf("/me/onlineMeetings/%s/transcripts?$select=id,meetingId,createdDateTime",
    url.PathEscape(meetingID))`.
  - `c.GetAll` handles `@odata.nextLink`.
  - `len(result) == 0` → `ErrNoTranscripts`.
  - Validate that each ID is non-empty; skip malformed entries with a warning
    path in `cmd`.
- `GetTranscriptVTT`:
  - `path := fmt.Sprintf("/me/onlineMeetings/%s/transcripts/%s/content?$format=text/vtt",
    url.PathEscape(meetingID), url.PathEscape(transcriptID))`.
  - `c.GetRaw`.
  - Verify `IsVTT(content)`; if not, return a decode error with the first line
    (truncated, no transcript body in the error).
  - On `SpeakerAttributionNotAllowed`, retry once with
    `Accept: application/vnd.microsoft.graph.transcript+text`.
- Add tests for IDs containing `/`, `+`, `=`; Graph's examples are URL-safe
  base64 but a path segment must not split on `/`.

### 6.2 `internal/graph/client.go` additions

Three small, non-breaking changes:

1. **Expose the Graph error code.** Add `InnerErrorCode string` to
   `HTTPError` and populate it in `do` and `GetRaw` by parsing the full
   response body before truncating `Body` to 200 chars. Graph errors look like:

   ```json
   {"error":{"code":"Forbidden","message":"…","innerError":{"code":"GraphAccessToTranscriptsDisabled"}}}
   ```

   Without this, the 200-char `Body` snippet can cut off `innerError`, making
   the failure indistinguishable from a generic 403.

2. **Content negotiation.** Add:

   ```go
   func (c *Client) GetRawWithAccept(ctx context.Context, path, accept string) ([]byte, error)
   ```

   Use it only for the `SpeakerAttributionNotAllowed` retry. The normal VTT
   request can keep using `GetRaw` with `$format=text/vtt`.

3. **Scope introspection for `auto`.** Add:

   ```go
   // HasScopes reports whether the client's access token grants every scope.
   // Delegated Graph access tokens carry a space-separated "scp" claim.
   // Returns false on any decode failure; callers then choose the browser path
   // where one exists, or a corrective error for transcript-only refs.
   func (c *Client) HasScopes(scopes ...string) bool
   ```

   Implement by splitting the JWT on `.`, `base64.RawURLEncoding`-decoding the
   payload, and unmarshalling `{"scp":"…"}`. Do not verify the signature (the
   token came from our own token endpoint) and never log the token or claims.
   Put the JWT parsing in `internal/graph/auth.go` so `auth status` can reuse
   it later.

Optional: a transcript-specific `context` deadline. The client's
`http.Client{Timeout: 30 * time.Second}` is fine for normal VTT sizes, but a
3-hour transcript on a slow link could exceed it. Pass a 2-minute
`context.WithTimeout` from the command layer instead of changing the global
client.

### 6.3 New file: `cmd/transcripts.go`

Responsibilities:

- `transcriptSource` constants (`auto`, `graph`, `browser`).
- `chooseTranscriptSource(c, ref, requested) (source, reason, error)`:
  - `graph` → return `graph`; the Graph call will produce the corrective
    missing-scope error if needed.
  - `browser` → return `browser` only if the ref supports a chat/recording
    lookup; otherwise error.
  - `auto` → compute the required scopes for the ref (§5.2.1), call
    `c.HasScopes(...)`, and return `graph` when all are present; otherwise
    return `browser` with `reason = "transcript scopes not granted"` if the ref
    supports it, or a corrective error if it does not.
  - The caller prints `reason` to `c.ErrOrStderr()` when it differs from the
    requested mode. Never print it to stdout.
- `resolveTranscriptMeeting(ctx, c, ref) (meetingID, joinURL string, event *graph.CalendarEvent, err error)`:
  - `RefTranscript` → return `r.MeetingID`, no event.
  - `RefEvent` → `graph.GetCalendarEvent`; use `e.OnlineMeeting.JoinURL`.
  - `RefMeeting`:
    - `MeetingID` starts with `http` → treat as a join URL.
    - short ID or `AAMk…` → resolve as a calendar event (the `meetings list`
      cache stores event IDs under `KindMeeting`).
    - otherwise → treat as an online meeting ID directly.
  - `RefChat` → Graph unsupported; return guidance.
- `selectTranscript(list, id, date) (graph.Transcript, error)`.
- `fetchGraphTranscript(ctx, c, ref, flags) (result, error)`.
- `renderTranscript(result, flags) (string, error)`.
- Shared by `cmd/meetings.go` and `cmd/read.go`.

`cmd/read.go` gains:

```go
case graph.RefTranscript:
    return readTranscript(ctx, c, w, r, asJSON, outPath, flags)
```

That makes the already-parsed ref form reachable from `teamscli read` as well.

`cmd/meetings.go` changes:

- `newMeetingsTranscriptCmd` adds the flags in §5.2 and branches on
  `r.Kind`/`--source`.
- Add `newMeetingsTranscriptsCmd` (list) and
  `newMeetingAcquireTranscriptsCmd` (bulk) to `NewMeetingsCmd`.

`main.go` needs no change: `buildRoot` already wraps every `meetings`
subcommand with `WrapWithPresenter` (`main.go:187-196`).

### 6.4 Ref disambiguation (important)

The ref grammar in `ARCHITECTURE.md` calls `meeting:<meetingId>` an online
meeting, but `cmd/meetings.go` currently uses `RefMeeting` for calendar event
IDs from `meetings list`. Until now this was harmless because only
`meetings show` consumed it.

To avoid breaking existing short IDs:

1. `event:<id>` is always a calendar event.
2. `meeting:<join-url>` is always a join URL.
3. `meeting:<id>` is resolved in this order:
   - short ID → calendar event (cache is populated by `meetings list`);
   - native ID starting with `AAMk` → calendar event;
   - anything else → online meeting ID.
4. Add `--meeting-id` as an explicit escape hatch if a calendar event ID does
   not start with `AAMk` in some tenant. Document it in `--help`.

Do not change `ParseRef` semantics in phase 1; keep the heuristic in the
transcript resolver so other commands are unaffected.

---

## 7. Output contracts

### 7.1 `meetings transcript --json` (additive, backward compatible)

Existing fields stay:

```json
{
  "topic": "string",
  "recordingUrl": "string",
  "meetingEnd": "string",
  "transcript": "string"
}
```

New fields:

```json
{
  "source": "graph|browser",
  "meetingId": "string",
  "transcriptId": "string",
  "createdDateTime": "string",
  "vtt": "string — only present when --vtt is passed"
}
```

- Graph path: `recordingUrl` is empty, `meetingEnd` is the calendar event end
  when available, `topic` is the calendar subject when available.
- Browser path: `source: "browser"`, existing values unchanged.
- Do not emit the VTT body twice. With `--json --vtt`, include `vtt` and omit
  `transcript` (or keep both only if the caller asked for both; pick one and
  document it).

### 7.2 `meetings transcripts --json`

One object per transcript, no footer:

```json
{"meetingId":"…","id":"…","createdDateTime":"…","ref":"transcript:<meetingId>:<transcriptId>","transcriptContentUrl":"…"}
```

No `_pagination` trailer: the list is bounded per meeting and `GetAll` follows
next links internally. If a meeting ever exceeds the 20-page guard, return an
error rather than a partial list.

### 7.3 Bulk `--json`

One object per outcome:

```json
{"status":"downloaded","meetingId":"…","transcriptId":"…","subject":"Weekly Engineering Sync","createdDateTime":"…","vttFile":"2026-11-05-weekly-engineering-sync-a1b2c3d4.vtt","txtFile":"…"}
{"status":"skipped","meetingId":"…","transcriptId":"…","reason":"already in manifest"}
{"status":"warning","meetingId":"…","reason":"no transcript for this occurrence"}
```

Warnings go to stdout as records in `--json` mode and to stderr in plain mode.
Fatal errors go to stderr and exit non-zero.

---

## 8. Bulk acquisition details (phase 2)

### 8.1 File naming and safety

- Raw VTT: `YYYY-MM-DD-<subject-slug>-<short>.vtt`
- Plain text: `YYYY-MM-DD-<subject-slug>-<short>.txt`
- `<short>` = `idcache.ShortID(transcriptID)` (first 4 bytes of SHA-256,
  8 hex chars), matching the project's short-ID convention.
- Write with `O_CREATE|O_EXCL`, mode `0600`; refuse to overwrite unless
  `--force`.
- Slug: lowercase, ASCII, non-alphanumerics → `-`, collapse runs, trim to
  ~60 chars; collisions get the `<short>` suffix.
- Never write outside `--out`; reject `..` and symlinked paths (follow the
  `resolveDownloadPath` precedent in `cmd/blobs.go`).

### 8.2 Manifest

`<out>/.transcript_manifest.json`:

```json
{
  "version": 1,
  "downloaded": {
    "<meetingId>:<transcriptId>": {
      "meetingId": "…",
      "transcriptId": "…",
      "createdDateTime": "…",
      "subject": "…",
      "rawFilename": "…",
      "rawSha256": "…",
      "cleanedFilename": "…",
      "cleanedSha256": "…"
    }
  }
}
```

- Load at start; on re-run, verify file existence and SHA-256 before skipping.
- Write atomically: temp file in the same directory, `fsync`, `rename`.
- A hash mismatch is fatal (corrupted evidence), not a silent re-download.
- Do not include chat evidence in phase 1 of the manifest; add it only if
  `--include-chat` is implemented.

### 8.3 Pagination and limits

- Calendar: max 31 days, `$top=100` per day, follow next links with the
  existing `GetAll` 20-page cap.
- Transcripts: max 100 per meeting; abort with a clear error if exceeded.
- Artifact: max 4 MB per VTT (safety bound, same as the Python utility).
- Throttling: retry `429`/`503` up to 3 times, honouring `Retry-After`, with
  jitter. Do not retry `401/403/404`.

---

## 9. Error handling

Every `cmd/` error must be corrective:

```text
transcript access denied — the app needs delegated OnlineMeetingTranscript.Read.All
with admin consent; run: teamscli auth login after setting TEAMSCLI_SCOPES
```

`--source auto` handles permission/scope failures by falling back to the
browser path for refs that support it, with a stderr note. It does not treat
these as command failures. `--source graph` never falls back and returns the
corrective error below.

Specific mappings:

- **Scopes absent from the token** (`auto`): use the browser path, print
  `note: transcript scopes not granted; using browser source`. For a
  `transcript:` ref there is no browser equivalent; return:
  `transcript refs require Graph transcript access — set TEAMSCLI_SCOPES to
  include OnlineMeetings.Read OnlineMeetingTranscript.Read.All, re-run
  teamscli auth login, or use: teamscli meetings transcript <event:…>`
- **`--source graph` with scopes absent or a generic 403**:
  mention `TEAMSCLI_CLIENT_ID`, `TEAMSCLI_TENANT_ID`, `TEAMSCLI_SCOPES`, and
  re-login; do not launch Chrome.
- **`GraphAccessToTranscriptsDisabled`**:
  - `auto`: fall back to browser, note
    `note: Graph transcript access is disabled for this tenant; using browser source`.
  - `graph`: `Graph transcript access is disabled for this tenant — ask a Teams
    admin to enable "Graph API access to transcripts".`
- **`SpeakerAttributionNotAllowed`**:
  retry unattributed; if that also fails, `auto` falls back to browser with a
  note; `graph` surfaces the inner code.
- `ErrNoTranscripts`:
  `no transcripts found — the meeting may not have been transcribed, may have
  expired, or transcription may be disabled; run: teamscli meetings list to
  find another meeting`.
- 404 on a meeting ref:
  `meeting not found or expired — re-run: teamscli meetings transcripts <ref>`.

Do not compare errors with `==`; use `errors.Is`/`errors.As`. Add sentinel
errors for the cases callers branch on.

---

## 10. Tests

### 10.1 `internal/graph/transcripts_test.go`

Use the existing `withTestServer` helper (`internal/graph/mail_test.go:16-25`),
which sets `Client.baseURL` to an `httptest.Server`. No keychain, no network.

- `joinWebURLFilter`:
  - a join URL with `%3a`, `%40`, `?`, `&`, and an already-encoded segment;
  - assert the exact double-encoded output matches the Python algorithm.
- `ResolveOnlineMeetingID`:
  - one result → ID;
  - zero results → `ErrOnlineMeetingNotFound`;
  - 403 with `GraphAccessToTranscriptsDisabled` → error exposes the inner code.
- `ListMeetingTranscripts`:
  - one page;
  - two pages with `@odata.nextLink`;
  - empty `value` → `ErrNoTranscripts`;
  - malformed ID skipped or rejected (decide and test).
- `GetTranscriptVTT`:
  - 200 `text/vtt` → bytes start with `WEBVTT`;
  - 200 HTML/JSON → non-VTT error;
  - 403 `SpeakerAttributionNotAllowed` → retries with the unattributed
    `Accept` header and succeeds;
  - 404 → `HTTPError`.
- Path escaping:
  - meeting/transcript IDs containing `/`, `+`, `=` produce the expected
    request path (assert `r.URL.EscapedPath()` in the test handler).

### 10.2 `cmd/transcripts_test.go`

Pure functions, no keychain/network:

- `selectTranscript`: `--id`, `--date`, newest-wins, no-match.
- Ref routing: `transcript:`, `event:`, `meeting:<url>`, `meeting:<short>`,
  `chat:` (error).
- Plain and JSON formatters: field names, ref hints, `--vtt` presence/absence.
- `--out` path resolution: file vs directory, overwrite refusal, traversal
  rejection.
- Flag validation: `--source graph` with a chat ref returns the corrective
  error before any API call; `--date` parses.
- `HasScopes`: a fabricated JWT payload with
  `{"scp":"OnlineMeetings.Read OnlineMeetingTranscript.Read.All"}` returns true
  for both, false for a missing scope; malformed/opaque tokens return false
  without panicking.
- `chooseTranscriptSource` (table-driven):
  - scopes present + `auto` → `graph`;
  - scopes absent + `auto` + `event:`/`meeting:<url>` → `browser` with the
    fallback reason;
  - scopes absent + `auto` + `transcript:`/`meeting:<id>` → corrective error;
  - `--source graph` → `graph` regardless of scopes;
  - `--source browser` + `transcript:` → corrective error (no browser
    equivalent);
  - `--source browser` + `event:` → `browser`.

Per `CLAUDE.md`, Layer 1 tests must never reach `keychain.ResolveDefault()` or
`keychain.Load()`. Keep tests at argument/ref validation or use the pure
formatters.

### 10.3 Manual acceptance

```sh
export TEAMSCLI_CLIENT_ID='<app-id>'
export TEAMSCLI_TENANT_ID='<tenant-id>'
export TEAMSCLI_SCOPES='Mail.Read Chat.ReadWrite Calendars.Read OnlineMeetings.Read OnlineMeetingTranscript.Read.All User.Read offline_access'

teamscli auth login --profile work
teamscli meetings transcripts event:<event-id> --profile work
teamscli meetings transcript transcript:<meeting-id>:<transcript-id> --profile work --vtt > /tmp/out.vtt
m365 teams meeting transcript get --meetingId <meeting-id> --id <transcript-id> --outputFile /tmp/m365.vtt
diff /tmp/out.vtt /tmp/m365.vtt
```

The VTT bodies should match. If they differ only in line endings or a BOM,
normalise in the comparison, not in the CLI output.

Source-selection acceptance:

- **Profile without transcript scopes, default `auto`:**
  - `teamscli meetings transcript event:<event-id>` → browser path, with
    `note: transcript scopes not granted; using browser source` on stderr.
  - `teamscli meetings transcript chat:<chat-id>` → browser path, no note
    needed (chat is browser by definition).
  - `teamscli meetings transcript transcript:<mid>:<tid>` → corrective error;
    no Chrome launch, because there is no browser equivalent.
  - `teamscli meetings transcript event:<event-id> --source graph` →
    corrective missing-scope error; no Chrome launch.
- **Profile with transcript scopes, default `auto`:**
  - `teamscli meetings transcript event:<event-id>` → Graph path; assert no
    Chrome process is spawned (e.g. no browser log lines, fast exit).
  - `teamscli meetings transcript transcript:<mid>:<tid> --vtt` → Graph VTT.
- `--source browser` with the same event ref → existing path still works even
  when scopes are present.
- A meeting with no transcript → `ErrNoTranscripts` with guidance (do not fall
  back; absence is not a permission problem).

---

## 11. Optional auth improvements

These are not required for phase 1 but reduce friction:

1. **Configurable redirect URI.** `internal/graph/auth.go:95-99` hardcodes
   `http://localhost:3199`. Add `TEAMSCLI_REDIRECT_URI` (default unchanged) so
   an existing app registration with a different localhost redirect can be
   reused. This is a small, isolated change.
2. **Show scopes in `auth status`.** The JWT `scp` helper added in phase 1 can
   be reused to print granted scopes. This turns "why did it choose the
   browser?" into a one-line answer. Do not log the token.
3. **Incremental consent.** Instead of a full re-login after changing
   `TEAMSCLI_SCOPES`, request the extra scopes on the next 403. This is more
   complex and should be deferred; explicit re-login is predictable, and the
   automatic browser fallback already keeps the CLI usable without it.

---

## 12. Documentation updates (in the implementation PR)

- `docs/meetings.md`
  - Add `meetings transcripts` and `meetings acquire-transcripts`.
  - Expand `meetings transcript`: ref routing table, `--source`, `--date`,
    `--id`, `--out`, `--vtt`, JSON schema additions.
  - Document `--source auto`: Graph when the token has the required scopes,
    browser otherwise; transcript scopes are opt-in and never requested by
    default; fallback prints a stderr note.
  - Replace the "Why browser automation" section's absolute claim with
    "browser automation is the fallback when Graph transcript consent is not
    available".
- `docs/auth.md`
  - Document `TEAMSCLI_CLIENT_ID`, `TEAMSCLI_TENANT_ID`, `TEAMSCLI_SCOPES`.
  - Add the transcript scope/consent/redirect checklist.
  - Document that changing scopes requires logout + login.
- `ARCHITECTURE.md`
  - Correct the scopes table: the compiled-in defaults do **not** include the
    transcript scopes; they are opt-in via `TEAMSCLI_SCOPES`.
  - Update the package structure with `internal/graph/transcripts.go` and
    `cmd/transcripts.go`.
  - Add the transcript endpoints to the Graph notes.
- `CLAUDE.md`
  - Known quirks: double-encoded `JoinWebUrl` filter; opaque online meeting
    IDs; recurring meetings share one online meeting; transcript tenant
    error codes.
- `.claude/skills/teamscli/SKILL.md`
  - Explain the default `auto` behaviour: Graph when scopes are present,
    browser otherwise, with a stderr note. Agents do not need to branch.
  - Note that `transcript:` refs require Graph scopes; `chat:` refs always use
    the browser path.
  - Note that the Graph path does not spawn Chrome.
- `README.md`
  - One paragraph on the two transcript backends and the consent requirement.

---

## 13. Implementation phases

### Phase 0 — verification spike (no code)

- Confirm Entra permissions, redirect URI, tenant transcript setting.
- Run the m365 probes in §4.1.
- Record the result in the PR description (no secrets, no real IDs).

### Phase 1 — single-meeting Graph path + scope-aware auto

- `internal/graph/transcripts.go` + client error-code/Accept additions.
- `Client.HasScopes` / JWT `scp` helper in `internal/graph/auth.go`.
- `cmd/transcripts.go` shared resolver, scope-aware source chooser, selector,
  formatter.
- Extend `meetings transcript`; wire `read transcript:<…>`.
- Tests + docs for `meetings transcript` and the fallback behaviour.

**Exit criteria:** with scopes, `meetings transcript transcript:<mid>:<tid>
--vtt` returns the same VTT as `m365 teams meeting transcript get`; with
scopes absent, `event:`/`chat:` refs use the browser path automatically with a
stderr note and `transcript:` refs return a corrective error; `--source graph`
never launches Chrome; `event:`/`meeting:` refs select the correct occurrence.

### Phase 2 — list + bulk

- `meetings transcripts <ref>`.
- `meetings acquire-transcripts` with manifest, limits, retries.
- Tests for pagination, selection, naming, manifest, and error mapping.

**Exit criteria:** a 7-day range produces one VTT/TXT pair per transcribed
meeting, re-running skips everything, and a single 403 does not abort the
whole run unless it is `GraphAccessToTranscriptsDisabled`.

### Phase 3 — polish (optional)

- `auth status` scope display.
- Configurable redirect URI.
- `--include-chat` using the existing chat/history code.
- Short IDs for transcripts (`transcript:<8hex>`), if the long refs prove
  awkward for agents.

---

## 14. Risks and open questions

| Risk | Impact | Mitigation |
|---|---|---|
| No admin consent / tenant transcript API disabled | Graph path unusable | Transcript scopes stay out of the default handshake; `auto` falls back to the browser path with a stderr note; verify in phase 0 |
| Automatic fallback masks a real Graph failure | Wrong backend / confusing output | Fall back only on missing scopes and consent/permission/tenant-setting 403s; never on 401/404/429/5xx; always note the fallback on stderr |
| Default first-party client cannot be granted the scopes | Login fails when adding scopes | Use a dedicated app registration via `TEAMSCLI_*` env vars |
| Redirect URI mismatch | Login fails | Add `http://localhost:3199` in Entra, or implement `TEAMSCLI_REDIRECT_URI` |
| Recurring meeting returns the wrong occurrence | Wrong transcript downloaded | Filter by `createdDateTime` UTC date for `event:` refs; `--date`/`--id` overrides |
| Graph throttling on bulk runs | Partial acquisition | Sequential requests, `Retry-After` backoff, manifest for resume |
| Speaker attribution disabled | `text/vtt` 403 | Retry unattributed format; document the loss of speaker names |
| `HTTPError.Body` truncation hides `innerError.code` | Wrong error diagnosis | Add `InnerErrorCode` to `HTTPError` |
| VTT content is sensitive | Accidental logging | Never log transcript bodies; `0600` files; no telemetry |
| `meeting:` ref ambiguity | Wrong resource resolved | Heuristic in §6.4 + `--meeting-id` escape hatch |

Resolved decisions:

1. `auto` selects Graph only when the token has the scopes required by the
   ref; otherwise it uses the browser path when one exists. `chat:` refs always
   use the browser path because a chat has no join URL. Transcript scopes are
   never requested unless `TEAMSCLI_SCOPES` names them, so users without admin
   consent can still log in.

Open questions for the maintainer:

1. Should the bulk command default to `--out .` or require `--out`? (Recommended:
   require it to avoid writing transcripts into an arbitrary CWD.)
2. Should `--json --vtt` include both `vtt` and `transcript`? (Recommended:
   `vtt` only, to avoid doubling large payloads.)
3. Is a `transcript:<8hex>` short ref worth adding, or are native refs
   acceptable for agents? (Recommended: defer.)

---

## 15. Out of scope

- Chat evidence acquisition in bulk (the Python utility's `chat_*.json`).
  teamscli already exposes chat via `history`/`read`; add `--include-chat`
  later if needed.
- Obsidian/knowledge-base publishing, Dreb agents, people resolution.
- Application-permission / app-only transcript access.
- Recordings (the `callRecording` API) — separate from transcripts.
- Replacing the SharePoint browser path. It remains the fallback for tenants
  where Graph transcript consent is unavailable.

---

## 16. References

- `m365` transcript list:
  `https://github.com/pnp/cli-microsoft365/blob/main/src/m365/teams/commands/meeting/meeting-transcript-list.ts`
- `m365` transcript get:
  `https://github.com/pnp/cli-microsoft365/blob/main/src/m365/teams/commands/meeting/meeting-transcript-get.ts`
- Graph `callTranscript` (v1.0):
  `https://learn.microsoft.com/en-us/graph/api/resources/calltranscript?view=graph-rest-1.0`
- Graph list transcripts (v1.0):
  `https://learn.microsoft.com/en-us/graph/api/onlinemeeting-list-transcripts?view=graph-rest-1.0`
- Graph get callTranscript content (v1.0):
  `https://learn.microsoft.com/en-us/graph/api/calltranscript-get?view=graph-rest-1.0`
- Graph get onlineMeeting, `JoinWebUrl` filter (v1.0):
  `https://learn.microsoft.com/en-us/graph/api/onlinemeeting-get?view=graph-rest-1.0`
- Teams transcript API admin settings:
  `https://learn.microsoft.com/en-us/microsoftteams/meeting-transcript-api-access`
- Microsoft Graph permissions reference:
  `https://learn.microsoft.com/en-us/graph/permissions-reference`
