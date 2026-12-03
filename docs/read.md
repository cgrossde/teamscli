# read

Print a single Teams or calendar resource identified by a `<ref>`.

## Usage

```
teamscli read <ref> [flags]
```

The ref determines what is fetched and how it is rendered. Supported ref kinds:

| Ref form | What is returned |
|---|---|
| `chat:<chatId>` | Chat metadata (type, members) + drill-down hint |
| `chat:<chatId>:<messageId>` | One chat message |
| `channel:<channelId>` | Channel identity + drill-down hint; team resolved from cache |
| `channel:<channelId>:<messageId>` | One channel post **plus all its replies**, indented |
| `channel:<channelId>:<messageId>:<replyId>` | Parent post + the specific reply |
| `team:<teamId>/channel:<channelId>` | Channel identity + drill-down hint (also accepted; native IDs) |
| `team:<teamId>/channel:<channelId>:<messageId>` | One channel post + replies (also accepted; native IDs) |
| `team:<teamId>/channel:<channelId>:<messageId>:<replyId>` | Parent post + specific reply (also accepted; native IDs) |
| `event:<eventId>` | Calendar event: subject, time, organizer, attendees, join URL, body |
| `transcript:<meetingId>:<transcriptId>` | One meeting transcript (Graph; speaker-labelled plain text, or a JSON record with `--json`) |
| `user:<upn-or-email>` | Directory user — display name, UPN, mail, title, department, office, company, manager chain, direct reports |
| `mail:<id>` | One Outlook email message: headers, body (Markdown), attachment list |
| `thread:<id>` | Full email conversation thread (all messages, oldest → newest) |
| `https://teams.microsoft.com/l/...` | Deeplink — auto-parsed to one of the Teams forms above |
| `https://outlook.office.com/mail/inbox/id/...` | Outlook Web deeplink — auto-parsed to `mail:<id>` |
| `blob:<8hex>` | Download a cached inline image or SharePoint attachment (see § Blobs) |
| `https://*.sharepoint.com/...` | Download a SharePoint or OneDrive file via the browser session (see § SharePoint files) |
`meeting:` refs are parsed by the grammar but are **not** handled by `read` —
pass a `calendar` or `meetings` command instead. `transcript:` refs are handled
when the Graph transcript scopes are available; without them, use
`teamscli meetings transcript <event:…>` for the automatic browser fallback.

## Flags

| Flag | Default | Description |
|---|---|---|
| `--json` | false | Emit JSON output (see schema below) |
| `--pretty` | false | Render HTML message bodies with ANSI formatting (chat/channel messages only) |
| `--orig-id` | false | Use native Graph IDs in drill-down hints instead of short IDs (no effect on `--json` output, which always includes both) |
| `--profile` | default profile | Credential profile to use |
| `--show-body` | false | Include the event body/description (for `event:` refs only) |
| `--out <path>` | *(current directory)* | Destination for blob, SharePoint, and transcript downloads. Accepts a file path (written verbatim) or a directory (writes `<dir>/<original-name>`). Refuses to overwrite an existing file. |
`--profile` is optional on every command. When omitted the default profile set by `teamscli auth default` is used.

## Output format

### `chat:<chatId>` — plain text

```
Chat: Alice / Bob (oneOnOne)
Members: Alice Smith, Bob Jones
→ teamscli history chat:<chatId>
```

### `chat:<chatId>:<messageId>` — plain text

```
Alice Smith · 2026-05-21 09:14
Hey, are you joining the standup?
→ teamscli read chat:<chatId>:<messageId>
```

With `--pretty` the message body is rendered with ANSI colour and bold when the source content-type is `html`.

### `channel:<channelId>` — plain text

```
Channel: channel:5517cd71
→ teamscli history channel:5517cd71
```

Also accepted: `team:<teamId>/channel:<channelId>` (native IDs).

### `channel:<channelId>:<messageId>` — plain text

Fetches the post and all replies. Replies are indented with `  ↳`:

```
Alice Smith · 2026-05-20 14:30
Anyone have thoughts on the new deployment process?
→ teamscli read channel:6b88f345:1716284400000
  ↳ Bob Jones · 2026-05-20 14:45
  ↳ LGTM, let's go with option B.
  ↳ → teamscli read channel:6b88f345:1716284400000:<replyId>
```

### `channel:<channelId>:<messageId>:<replyId>` — plain text

Fetches the parent post and the single targeted reply, indented:

```
Alice Smith · 2026-05-20 14:30
Anyone have thoughts on the new deployment process?
→ teamscli read channel:6b88f345:1716284400000
  ↳ Bob Jones · 2026-05-20 14:45
  ↳ LGTM, let's go with option B.
  ↳ → teamscli read channel:6b88f345:1716284400000:<replyId>
```

### `event:<eventId>` — plain text

```
Subject:   Sprint Review
Time:      2026-05-22 10:00
Organizer: Alice Smith <alice@contoso.com>
Attendees: Bob Jones (accepted), Carol Ng (none)
Join URL:  https://teams.microsoft.com/l/meetup-join/...

Agenda:
1. Demo
2. Retrospective
```

### `user:<upn-or-email>` — plain text

```
Name:         Doe, Jane
UPN:          jane.doe@example.com
Mail:         jane.doe@example.com
Title:        Example Title
Department:   Example Department
Office:       BLDG, ROOM
Company:      Example Corp
MRI:          8:orgid:00000000-0000-0000-0000-00000000aaaa

Manager chain (closest first):
  L2:    Roe, Richard  richard.roe@example.com  [Example Department]  → teamscli read user:5d1e2f3a
  L1:    Lin, Alex     alex.lin@example.com     [Example Department]  → teamscli read user:9b8c7d6e
  Board: Kim, Sam      sam.kim@example.com      [Example Department]  → teamscli read user:1a2b3c4d

Direct reports (2):
  Doe, John   john.doe@example.com  [Example Department]  → teamscli read user:c94894b7
  Roe, Mary   mary.roe@example.com  [Example Department]  → teamscli read user:ec6c3175
```

Levels count down from the Board (`L1` = one below the Board); the first line
is the direct manager. Every row ends with a drill-down to that person.

When Plane A is unavailable (no cached snapshot or token error), the output contains only the four basic Graph fields (`Name`, `UPN`, `Mail`, optional `Title`).

### `mail:<id>` — plain text

Fetches one Outlook message. Body is converted from HTML to Markdown by `graph.HTMLToMarkdown`.
Attachments are fetched separately when `hasAttachments` is true (name-only; MIME bodies are not downloaded).

```
────────────────────────────────────────────────────────────────────────
● Q3 Budget Review — please confirm attendance
From:    Alice Smith <alice@contoso.com>
To:      Bob Jones <bob@contoso.com>
Date:    Mon, 02 Jun 2026 09:14:05 CEST
Attach:  yes (1 file(s))
  → teamscli mail attachment mail:a1b2c3d4:1   Q3-Budget.xlsx

Hi Bob, please confirm…

────────────────────────────────────────────────────────────────────────
  → teamscli mail thread thread:7f8e9a0b
```

`●` = unread; `✓` = read. The thread drill-down is always emitted — the conversation may have additional messages.

### `thread:<id>` — plain text

Fetches all messages in a conversation thread, oldest → newest. Quote chains are stripped from each message body. Messages are numbered `[N/total]`.

```
────────────────────────────────────────────────────────────────────────
[1/3] ● Q3 Budget Review — please confirm attendance
From:    Alice Smith <alice@contoso.com>
To:      Bob Jones <bob@contoso.com>
Date:    Mon, 02 Jun 2026 09:14:05 CEST

Hi Bob, please confirm…
────────────────────────────────────────────────────────────────────────
[2/3] ✓ Re: Q3 Budget Review — please confirm attendance
…
```

When more messages exist beyond the default limit a next-page hint is appended:

```
→ teamscli mail thread --cursor <cursor>
```

## JSON schema

All message refs (`chat:<id>:<msgId>`, `team:…:<msgId>`, `team:…:<msgId>:<replyId>`) share this schema. For a channel message ref the root message is emitted first, then each reply — one JSON object per line (NDJSON).

```jsonc
// Message object
{
  "id":              "1716284400000",         // string — message ID
  "from":            "Alice Smith",           // string — display name or app name
  "createdDateTime": "2026-05-21T09:14:00Z",  // string — RFC 3339
  "body":            "Hey, are you joining?", // string — plain text (HTML stripped)
  "type":            "message",               // string
  // optional fields, present only when non-empty:
  "replyToId":   "1716284300000",
  "attachments": [
    {
      "id":          "abc123",
      "contentType": "reference",
      "contentUrl":  "https://...",
      "name":        "report.pdf"
    }
  ],
  "reactions": [
    { "reactionType": "like" }
  ],
  // blobs — only when the message contains inline images or SharePoint attachments:
  "blobs": [
    { "id": "blob:a3f2b1c8", "source": "image",      "url": "https://...api.asm.skype.com/..." },
    { "id": "blob:7c1e9d22", "source": "attachment",  "url": "https://contoso.sharepoint.com/...", "name": "proposal.pdf" }
  ]
}
```

**`chat:<chatId>` JSON** (`--json`):

```jsonc
{
  // fields from the Graph Chat resource, as returned by /me/chats/<id>?$expand=members
}
```

**`channel:<channelId>` JSON** (`--json`):

```jsonc
{
  "channelId":      "<nativeChannelId>",
  "channelShortId": "channel:5517cd71"
}
```

**`event:<eventId>` JSON** — raw Graph CalendarEvent resource.

**`user:<upn>` JSON**:

```jsonc
{
  "id":                "00000000-0000-0000-0000-00000000aaaa",  // Graph AAD object ID
  "short_id":          "user:c94894b7",
  "displayName":       "Doe, Jane",
  "userPrincipalName": "jane.doe@example.com",
  "mail":              "jane.doe@example.com",
  "jobTitle":          "Example Title",
  // Plane A fields — omitted entirely when Plane A is unavailable or value is empty:
  "department":        "Example Department",
  "officeLocation":    "BLDG, ROOM",
  "companyName":       "Example Corp",
  "givenName":         "Jane",
  "surname":           "Doe",
  "mri":               "8:orgid:00000000-0000-0000-0000-00000000aaaa",
  // Arrays — omitted entirely when Plane A is unavailable; empty array [] when available but section empty:
  "manager_chain": [
    {
      "level":             1,
      "displayName":       "Roe, Richard",
      "userPrincipalName": "richard.roe@example.com",
      "email":             "richard.roe@example.com",
      "jobTitle":          "Example Title",
      "department":        "Example Department",
      "mri":               "8:orgid:00000000-0000-0000-0000-00000000bbbb",
      "short_id":          "user:abcd1234"
    }
  ],
  "direct_reports": [
    {
      "displayName":       "Lin, Alex",
      "userPrincipalName": "alex.lin@example.com",
      "email":             "alex.lin@example.com",
      "jobTitle":          "Example Title",
      "department":        "Example Department",
      "mri":               "8:orgid:00000000-0000-0000-0000-00000000cccc",
      "short_id":          "user:ef012345"
    }
  ]
}
```

**`mail:<id>` JSON** (`--json`):

```jsonc
{
  "id":                    "<nativeExchangeItemId>",
  "short_id":              "mail:a1b2c3d4",
  "conversationId":        "<nativeConversationId>",
  "conversation_short_id": "thread:7f8e9a0b",
  "subject":               "Q3 Budget Review",
  "from":                  { "name": "Alice Smith", "address": "alice@contoso.com" },
  "toRecipients":          [{ "name": "Bob Jones", "address": "bob@contoso.com" }],
  "receivedDateTime":      "2026-06-02T09:14:05Z",
  "isRead":                false,
  "hasAttachments":        true,
  "body":                  "Hi Bob, please confirm…"  // Markdown
}
```

**`thread:<id>` JSON** (`--json`): emits one `mail:<id>` JSON object per message (NDJSON), followed by a `_pagination` trailer when more messages exist.

## Examples

```bash
# Read a 1:1 chat (short ID)
teamscli read chat:ec6c3175

# Read a single chat message
teamscli read chat:ec6c3175:1716284400000

# Read a channel post (expands all replies) — short ID
teamscli read channel:6b88f345:1716284400000

# Read a specific channel reply
teamscli read channel:6b88f345:1716284400000:1716284500000

# Same using native IDs (backward compat)
teamscli read "team:19:aaa@thread.tacv2/channel:19:bbb@thread.tacv2:1716284400000"

# Read with ANSI-formatted body
teamscli read --pretty chat:ec6c3175:1716284400000

# Read as JSON
teamscli read --json chat:ec6c3175:1716284400000

# Resolve a Teams deeplink
teamscli read "https://teams.microsoft.com/l/message/19:bbb@thread.skype/1716284400000?context=..."

# Read a calendar event
teamscli read event:AAMkAGQ1...

# Look up a directory user
teamscli read user:alice@contoso.com

# Read a single email message (short ID)
teamscli read mail:a1b2c3d4

# Read a single email message (native Exchange item ID)
teamscli read "mail:AAMkAGQ1..."

# Read a full email thread
teamscli read thread:7f8e9a0b

# Read as JSON
teamscli read --json mail:a1b2c3d4
teamscli read --json thread:7f8e9a0b

# Resolve an Outlook Web deeplink
teamscli read "https://outlook.office.com/mail/inbox/id/AAMkAGQ1..."
```

## Implementation

`cmd/read.go` dispatches on the `RefKind` returned by `graph.ParseRef`. Each handler calls a dedicated function in `internal/graph/`:

- `RefChat` → `graph.GetChat` + member list
- `RefChatMessage` → `graph.GetChatMessage`; blobs identified via `identifyMessageBlobs` and body rewritten with `blob:<id>` placeholders
- `RefChannel` → no API call; echoes the IDs from the parsed ref
- `RefChannelMessage` → `planea.GetChannelMessage` (Plane A CSA backend) + replies; blobs identified per message
- `RefChannelReply` → `planea.GetChannelMessage` + `planea.GetChannelReply`; the specific reply is matched by ID; blobs identified per message
- `RefEvent` → `graph.GetCalendarEvent`
- `RefUser` → `graph.GetUser` (Graph) + `planea.FetchShortProfile` + `planea.FetchOrgChart` (Plane A, non-fatal). Org chart entries with `managerLevel >= 1` form the manager chain; entries with `managerLevel == 0` (same level as subject) are rendered as direct reports. The subject's own entry (also level 0) is excluded. Plane A org-chart entries are side-effect upserted into the id cache. When Plane A is unavailable, only the four basic Graph fields are shown plus a `note: run: teamscli auth reauth …` hint.
- `RefMail` → `graph.GetMessage` (body as Markdown) + `graph.ListAttachments` when `hasAttachments`; formatted by `graph.FormatMailShow`
- `RefMailThread` → `graph.ListThread` (strips quote chains, auto-pages up to 5 pages); formatted by `graph.FormatMailThread`
- `RefBlob` → `readBlob` in `cmd/blobs.go`; resolves metadata from `idcache.ResolveBlob`, checks `blobcache.Has`, fetches on miss via the source-appropriate auth path
- `RefSharePoint` → `readSharePoint` in `cmd/read_sharepoint.go`; headless Chrome download via SharePoint REST `/_api/v2.1/shares/u!` endpoint; cache key is the canonical URL (nonce/recipient params stripped); result written to CWD or `--out`

JSON output calls `graph.FormatMessageJSON(m, blobs)` for Teams message types, which strips HTML from the body to plain text and includes a `blobs[]` array when blobs are present. The raw Graph structs are used for `event:` and `chat:` (metadata) refs. Mail refs use `graph.FormatMailMessageJSON`, which carries both the native ID and short ID for the message and its conversation.

Plain-text formatting is handled by `graph.FormatMessageWithAttachmentBlobIDs` (Teams; includes blob hints for attachment lines) and `graph.FormatMailShow`/`graph.FormatMailThread` (mail). ANSI rendering (with `--pretty`) calls `graph.HTMLToANSI` and only applies when `body.contentType == "html"` (Teams messages only; mail bodies are always converted to Markdown). Blob identification (`identifyMessageBlobs` in `cmd/blobs.go`) runs before formatting and rewrites `<img>` tags to `[name → teamscli read blob:<id>]` placeholders.


## Blobs

Messages with inline images or SharePoint attachments expose blob IDs so the agent can retrieve bytes on demand.

### How blob IDs surface

**Inline images** — pasted screenshots and inline images in HTML message bodies arrive as `<img src="https://…api.asm.skype.com/…">` tags. When a message is read or listed, each tag is replaced in the plain-text output with a placeholder:

```
[image-abc123.png → teamscli read blob:a3f2b1c8]
```

**SharePoint attachments** — file attachments whose `contentURL` points at a `*.sharepoint.com` host get an extra hint line in the `[file]` block:

```
  [file] proposal.pdf
  → https://contoso.sharepoint.com/sites/proj/proposal.pdf
  → teamscli read blob:7c1e9d22
```

Blob IDs also appear in the `blobs[]` array of JSON output from `history --json` and `read <message-ref> --json`:

```json
{"id":"blob:a3f2b1c8","source":"image","url":"https://...api.asm.skype.com/..."}
{"id":"blob:7c1e9d22","source":"attachment","url":"https://contoso.sharepoint.com/...","name":"proposal.pdf"}
```

### Downloading a blob

```
teamscli read blob:<8hex>
teamscli read blob:<8hex> --out <path>
teamscli read blob:<8hex> --json
```

Downloads the blob if not yet cached, then writes the file to the
current directory (using the original filename) or to `--out`. Refuses
to overwrite an existing file at the destination — pass `--out` to pick
a different name.

`--out` accepts a directory (writes `<dir>/<original-name>`) or a full
file path (writes verbatim). `--out` defaults to `.` (current directory).

Sample output:

```
blob:   blob:a3f2b1c8
source: image
name:   screenshot.png
bytes:  482103
path:   ./screenshot.png
```

JSON shape (one object):

```json
{"id":"blob:a3f2b1c8","source":"image","url":"https://...","name":"screenshot.png","path":"./screenshot.png","bytes":482103}
```

### Cache

- Bytes deduplicated on disk at `~/.cache/teamscli/<profile>/blobs/<2hex>/<8hex><ext>`. The cache is an internal optimisation; the user-facing artifact is the file you wrote with `--out` (or in CWD).
- Cap: **200 MiB** total. Each `Put` evicts oldest-by-mtime files until under cap.
- Blob metadata (URL + name) stored in `ids.db` with a **30-day TTL**. Re-running the originating `history` or `read <message-ref>` refreshes the TTL.
- Cache hit on a second `read blob:<id>` skips the network; only the local copy to the destination runs.

### Auth

- Inline images use `Authentication: skypetoken=<tok>` against `api.asm.skype.com`.
- SharePoint attachments use a `Bearer` token from a separate OAuth2 refresh-token grant targeting `https://<tenant>.sharepoint.com/.default`. The same Graph PowerShell `client_id` (`14d82eec-…`) is used.

### Limitations

- SharePoint share-link URLs (`/:b:/r/…`, `/:v:/g/…`, `/:p:/p/…`) cannot be retrieved via `read blob:<id>` (they need a browser session). Pass the URL directly — `teamscli read https://*.sharepoint.com/...` — to use the browser-based path; see § SharePoint files.
- Blob metadata is populated only by `read <message-ref>` and `history`. Running `read blob:<id>` with an unknown ID returns an error.

## SharePoint files

Pass a `https://*.sharepoint.com/...` URL directly to `read` to download
the file. This covers both classic team sites (`contoso.sharepoint.com`)
and personal OneDrive (`contoso-my.sharepoint.com`). Sharing-link nonces
(`?e=...`) and recipient hints (`?email=...`) are accepted but ignored
for cache keying.

```
teamscli read 'https://contoso-my.sharepoint.com/:p:/p/.../IQC_...?e=...'
```

The first call spawns headless Chrome using the teamscli profile,
navigates to the URL (which redirects through SSO when needed), and
downloads the file via the SharePoint REST `/_api/v2.1/shares/u!`
endpoint. The file is written to the current directory using its
original SharePoint filename. A subsequent call with the same URL skips
the Chrome step and copies from the on-disk cache.

```
teamscli read 'https://contoso-my.sharepoint.com/:p:/...'
teamscli read 'https://contoso-my.sharepoint.com/:p:/...' --out ~/Downloads/
teamscli read 'https://contoso-my.sharepoint.com/:p:/...' --out ~/deck.pptx
```

Output shape mirrors `read blob:<id>`:

```
blob:   blob:7c1e9d22
source: sharepoint
name:   Q3-Roadmap.pptx
bytes:  4382103
path:   ./Q3-Roadmap.pptx
```

The `--json` flag emits the same envelope as `read blob:<id>`. Once
downloaded, the cached copy is also reachable via
`teamscli read blob:7c1e9d22`.

### Auth model

Programmatic SharePoint access (Graph `/shares` or SharePoint REST with
a `*.sharepoint.com/.default` token) is blocked in tenants with Endpoint
DLP that strip `Files.Read.All`, `Sites.Read.All`, and `MyFiles.Read`
from public-client tokens. The browser path bypasses this because the
session cookies carry full Office 365 device-compliance proofs that DLP
respects.

### Limitations

- Requires Google Chrome / Chromium installed; the same profile populated
  by `teamscli auth login`.
- Maximum file size: **150 MiB** (capped because the browser-to-Go
  transport base64-encodes the bytes through Chrome's runtime).
- Sharing links that require explicit redemption per recipient may fail
  if the Chrome session is logged in as a different identity than the
  recipient hinted in `?email=`.
- Set `TEAMSCLI_SHAREPOINT_HEADFUL=1` to run Chrome non-headless when
  debugging an auth bounce.