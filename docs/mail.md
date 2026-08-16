# mail

Browse your Outlook inbox and sent items. Subcommands: `list`, `sent`, `show`, `thread`, `search`, `move`.

## Usage

```
teamscli mail list    [--since <date>] [--before <date>] [--unread] [--limit N] [--cursor <url>] [--json] [--profile <p>]
teamscli mail sent    [--since <date>] [--before <date>] [--limit N] [--cursor <url>] [--json] [--profile <p>]
teamscli mail show    <ref> [--html] [--threaded] [--json] [--profile <p>]
teamscli mail thread  <ref> [--limit N] [--cursor <url>] [--json] [--profile <p>]
teamscli mail search  <keywords...> [--from <addr>] [--in <folder>] [--unread] [--limit N] [--json] [--profile <p>]
teamscli mail move    <ref> --to <folder> [--json] [--orig-id] [--profile <p>]

Where `<ref>` is one of:

| Form | Resolves to |
|---|---|
| `mail:<8hex>` | A single message via the `KindMail` short-ID cache |
| `mail:<nativeId>` | Same, bypassing the cache (Exchange item IDs are long base64-ish strings) |
| `thread:<8hex>` | All messages in one conversation; short ID is `sha256(conversationId)[:4]` |
| `https://outlook.office.com/mail/inbox/id/<urlencoded>` | Outlook Web deeplink — auto-parsed |

`teamscli read mail:<ref>` and `teamscli read thread:<ref>` route to `mail show` / `mail thread` respectively.

## Flags

### `mail list`

| Flag | Default | Description |
|---|---|---|
| `--since <date>` | *(none)* | Lower bound (YYYY-MM-DD, Nd/Nw/Nm/Ny, today, weekday) |
| `--before <date>` | *(none)* | Upper bound (same formats) |
| `--unread` | false | Only return messages where `isRead = false` |
| `--limit N` | 20 | Max conversations per page |
| `--cursor <url>` | *(none)* | Pagination cursor from a previous `--json` response |
| `--json` | false | Emit NDJSON |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |


### `mail sent`

| Flag | Default | Description |
|---|---|---|
| `--since <date>` | *(none)* | Lower bound (YYYY-MM-DD, Nd/Nw/Nm/Ny, today, weekday) |
| `--before <date>` | *(none)* | Upper bound (same formats) |
| `--limit N` | 20 | Max conversations per page |
| `--cursor <url>` | *(none)* | Pagination cursor from a previous `--json` response |
| `--json` | false | Emit NDJSON |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

No `--unread` flag — sent items are always read.
### `mail show`

| Flag | Default | Description |
|---|---|---|
| `--html` | false | Print raw HTML body instead of Markdown |
| `--threaded` | false | Print the entire conversation, oldest first (strips quoted replies) |
| `--json` | false | Emit a single JSON object on one line |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

### `mail thread`

| Flag | Default | Description |
|---|---|---|
| `--limit N` | 50 | Max messages per page |
| `--cursor <url>` | *(none)* | Pagination cursor for very long threads |
| `--json` | false | Emit NDJSON |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

### `mail search`

| Flag | Default | Description |
|---|---|---|
| `--from <addr>` | *(none)* | Restrict to mail from this address (substring match, client-side) |
| `--in <folder>` | *(all folders)* | Search within a specific folder. Common English names are resolved to Graph well-known folder IDs automatically (locale-independent): `inbox`, `sent` / `sent items`, `drafts`, `deleted` / `deleted items`, `junk` / `junk email` / `spam`, `outbox`, `archive`. User-created folder names are passed through as-is. |
| `--unread` | false | Only unread messages |
| `--limit N` | 25 | Max results |
| `--json` | false | Emit NDJSON |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

`--since` / `--before` accept: `YYYY-MM-DD`, `today`, `yesterday`, `tomorrow`, weekday names (`monday` … `sunday`), or relative offsets `Nd` / `Nw` / `Nm` / `Ny` (e.g. `7d`, `2w`).

### `mail move`

| Flag | Default | Description |
|---|---|---|
| `--to <folder>` | *(required)* | Destination folder. Accepts well-known English aliases (`inbox`, `archive`, `deleted`, `junk`, `spam`, `drafts`, `sent`) or a raw Graph folder ID. |
| `--json` | false | Emit the moved message as a single JSON object |
| `--orig-id` | false | Use full native IDs in the returned drill-down hint |
| `--profile` | *(default profile)* | Credential profile to use |

Well-known folder aliases are resolved locale-independently via Graph well-known IDs. For custom/user-created folders, pass the raw Graph folder ID (obtainable from `GET /me/mailFolders`).

**Important:** Graph moves a message by creating a new copy in the destination and deleting the original. The message's native ID changes. The old `mail:<ref>` is immediately invalid after a successful move; use the new ref returned in the output. The local ID cache is updated automatically: the stale entry is evicted and the new ID is inserted.

## Output format

### `mail list`

One conversation block per separator:

```
Inbox · 3 conversation(s)

────────────────────────────────────────────────────────────────────────
● Q3 Release Approval Request
  Chen, Wei <wei.chen@example.com>
  Mon, 01 Jun 2026 18:47
  → teamscli mail show mail:a1b2c3d4
  → teamscli mail thread thread:5c8e9f02

────────────────────────────────────────────────────────────────────────
✓ Pre-Branch Summary Report
  Patel, Priya <priya.patel@example.com>
  Mon, 01 Jun 2026 21:43
  → teamscli mail show mail:7e1f2a90
```

Markers: `●` = unread, `✓` = read. Every row always emits a `mail show` hint. The `mail thread` hint is only emitted when the page-level dedup found more than one message from the same conversation in the current result window (`ThreadCount > 1`). Because the inbox query fetches the newest message per conversation, most rows will show only the `mail show` hint; the thread hint appears when multiple messages from the same thread happened to land on the same page.

### `mail sent`

Output format is identical to `mail list` except the header reads `Sent Items`:

```
Sent Items · 2 conversation(s)

────────────────────────────────────────────────────────────────────────
✓ Re: Project sync
  you@example.com
  Fri, 20 Jun 2026 09:12
  → teamscli mail show mail:b3c4d5e6

────────────────────────────────────────────────────────────────────────
✓ Meeting tomorrow?
  you@example.com
  Thu, 19 Jun 2026 17:44
  → teamscli mail show mail:f7a8b9c0
```

Drill-down hints (`mail show`, `mail thread`) and deduplication behavior are identical to `mail list`. JSON schema is also identical (see `mail list --json` below).

### `mail show` (single message)

Full header block followed by the Markdown body:

```
────────────────────────────────────────────────────────────────────────
● Subject line
From:    Display Name <email@example.com>
To:      Recipient One <r1@example.com>, Recipient Two <r2@example.com>
Cc:      CC Name <cc@example.com>, ... (N more)
Date:    Mon, 01 Jun 2026 18:47:33 CEST
Attach:  yes (2 files)
  → teamscli mail attachment mail:a1b2c3d4:1   filename.pdf
  → teamscli mail attachment mail:a1b2c3d4:2   image.png

[Markdown body]

────────────────────────────────────────────────────────────────────────
  → teamscli mail thread thread:5c8e9f02
```

The body is converted from HTML to Markdown. Use `--html` to see the raw HTML body (useful for copy-paste or debugging rendering issues).

**Quote-stripping is NOT applied in single-message mode.** The full body including any quoted reply chains is shown.

### `mail show --threaded` / `mail thread`

Each message in the conversation is shown oldest → newest, numbered `[N/total]`. Quote chains are stripped from each message body:

```
────────────────────────────────────────────────────────────────────────
[1/3] ● Original Subject
From:    Sender Name <sender@example.com>
To:      Recipient <r@example.com>
Date:    Mon, 01 Jun 2026 18:47:33 CEST

[New message content only — quoted reply chains stripped]

────────────────────────────────────────────────────────────────────────
[2/3] ● Re: Original Subject
From:    Responder Name <responder@example.com>
Date:    Mon, 01 Jun 2026 18:56:38 CEST

Approved 😊
```

### `mail search`

```
3 result(s) for "release approval":

────────────────────────────────────────────────────────────────────────
✓ Re: Subject
  Display Name  ·  Mon, 01 Jun 2026 19:18
  …snippet from bodyPreview…
  → teamscli mail show mail:b1c44a02
```

### `mail move`

```
moved
→ teamscli mail show mail:f3a1b2c4
[exit:0 | 512ms]
```

The returned ref is the **new** short ID for the moved message. The old ref is no longer valid.

With `--json`: emits a single JSON object (same schema as `mail show --json`, without `body`) and no plain-text footer.

## Quote-stripping (threaded mode)

Applied only to `mail show --threaded`, `mail thread`, and the `body` field in `--json` output of those commands.

The body is cut at the first line matching any of these patterns (case-insensitive):

| Pattern | Example |
|---|---|
| `^From:\s` | `From: Alice <alice@example.com>` |
| `^\*\*From:\*\*` | `**From:** Alice <alice@example.com>` (Outlook bold reply header after HTML→Markdown) |
| `^On .* wrote:` | `On Mon, Jun 1, 2026 at 10:00 AM Alice wrote:` |
| `^----- Original Message -----` | Outlook classic format |
| `^_{32,}` | Outlook horizontal rule (32+ underscores) |

Everything from the matching line to the end of the body is dropped.

**Known limitation:** inline-interleaved replies (where someone types their response *inside* the quoted block) are silently dropped along with the quote. Workaround: use `mail show <ref>` on the individual message, or `mail show <ref> --html`, to see the full unstripped body.

## JSON schema

### `mail list --json`

One object per conversation, plus a `_pagination` trailer when more pages exist:

| Field | Type | Notes |
|---|---|---|
| `id` | string | Native Exchange item ID of the newest message in the thread |
| `short_id` | string | `mail:<8hex>` |
| `conversationId` | string | Native Exchange conversation ID |
| `conversation_short_id` | string | `thread:<8hex>` |
| `subject` | string | Subject line |
| `from` | object | `{"name": "...", "address": "..."}` |
| `receivedDateTime` | string | RFC3339 UTC |
| `isRead` | bool | Read status of the newest message |
| `hasAttachments` | bool | |
| `bodyPreview` | string | First ~255 chars of the message body (server-side) |
| `threadCount` | int | Messages from this conversation seen in the current page window (always ≥ 1; page-scoped, not a full thread count) |

```json
{"id":"AAMkAGM...","short_id":"mail:a1b2c3d4","conversationId":"AAQkAGM...","conversation_short_id":"thread:5c8e9f02","subject":"Subject","from":{"name":"Alice","address":"alice@example.com"},"receivedDateTime":"2026-06-01T16:47:33Z","isRead":false,"hasAttachments":false,"bodyPreview":"Hi there...","threadCount":1}
{"_pagination":{"next_cursor":"https://graph.microsoft.com/v1.0/me/messages?..."}}
```

### `mail show --json`

Single object (no `_pagination`):

| Field | Type | Notes |
|---|---|---|
| `id` | string | Native Exchange item ID |
| `short_id` | string | `mail:<8hex>` |
| `conversationId` | string | |
| `conversation_short_id` | string | `thread:<8hex>` |
| `subject` | string | |
| `from` | object | |
| `toRecipients` | array | `[{"name": "...", "address": "..."}]` |
| `receivedDateTime` | string | RFC3339 UTC |
| `isRead` | bool | |
| `hasAttachments` | bool | |
| `body` | string | Markdown-converted body (no quote-stripping in single-message mode) |

### `mail thread --json`

Same schema as `mail show --json` for each message, with `body` quote-stripped. Emits a `_pagination` trailer when the thread has more than 50 messages.

### `mail search --json`

Same schema as `mail list --json` minus `threadCount`, plus `bodyPreview`.

### `mail move --json`

Single object (no `_pagination`). Same fields as `mail show --json` minus `body`:

| Field | Type | Notes |
|---|---|---|
| `id` | string | Native Exchange item ID of the **moved** (new) copy |
| `short_id` | string | `mail:<8hex>` of the new ID |
| `conversationId` | string | Unchanged — conversations survive a move |
| `conversation_short_id` | string | `thread:<8hex>` |
| `subject` | string | |
| `from` | object | `{"name": "...", "address": "..."}` |
| `toRecipients` | array | `[{"name": "...", "address": "..."}]` |
| `receivedDateTime` | string | RFC3339 UTC |
| `isRead` | bool | |
| `hasAttachments` | bool | |
| `bodyPreview` | string | First ~255 chars (server-side) |

## Drill-down hints

| Command | Hints emitted |
|---|---|
| `mail list` row | `→ teamscli mail show mail:<8hex>` always; `→ teamscli mail thread thread:<8hex>` only when `ThreadCount > 1` (multiple messages from same thread on same page) |
| `mail show` footer | `→ teamscli mail thread thread:<8hex>` (always) |
| `mail show` with attachments | `→ teamscli mail attachment mail:<8hex>:<idx>   <filename>` |
| `mail thread` rows | None (already inside the thread) |
| `mail search` rows | `→ teamscli mail show mail:<8hex>` |
| `mail move` | `→ teamscli mail show mail:<8hex>` (new ref of moved copy) |

## Attachments

`mail show` prints `Attach: yes (N files)` when `hasAttachments` is true, with stub hints for each attachment:

```
Attach:  yes (2 files)
  → teamscli mail attachment mail:a1b2c3d4:1   sonarqube-android.png
  → teamscli mail attachment mail:a1b2c3d4:2   release-summary.pdf
```

The `mail attachment` download command is not yet implemented; running it returns `error: not implemented yet`.

## Pagination

`mail list`, `mail sent`, and `mail thread` use the same `_pagination.next_cursor` contract as `history`:

- In `--json` mode: a `{"_pagination": {"next_cursor": "..."}}` trailer is emitted when more items exist.
- In plain-text mode: a `→ teamscli mail list … --cursor <url>` (or `teamscli mail sent … --cursor <url>`) line is emitted with all active flags reconstructed.

Pass `--cursor <url>` to continue from a previous page.

`mail thread` auto-follows up to 5 pages without a cursor; only emits a cursor for very long threads (>5 pages × `--limit`).

## Known Graph API constraints

- **`$filter=conversationId eq '...'` + `$orderby`** is rejected by some tenants. `mail thread` omits `$orderby` and sorts the results client-side after fetching all pages.
- **`$search` requires `ConsistencyLevel: eventual` header.** The client adds this header automatically for `mail search`.
- **`--from` is a client-side filter.** Combining `$search` with `$filter=from/emailAddress/address eq 'x'` is unreliable across tenants. `--from` performs a substring match after the result set is returned from Graph.
- **`mail move` changes the message ID.** Graph creates a new copy in the destination folder and removes the original; the native Exchange item ID is different on the returned object. The local ID cache evicts the stale entry automatically (`DeleteByNativeIDSilent`), but any short ID printed before the move is invalid afterwards.

## Required scopes

`Mail.Read` (read operations) and `Mail.ReadWrite` (move) — both included in the scope string at `internal/graph/auth.go`. Re-auth required if upgrading from a profile created before `Mail.ReadWrite` was added.

## Implementation

- `mail list`: `GET /me/messages?$select=...&$orderby=receivedDateTime desc&$top=N[&$filter=...]`
- `mail sent`: `GET /me/mailFolders/sentitems/messages?$select=...&$orderby=receivedDateTime desc&$top=N[&$filter=...]`
- `mail show`: `GET /me/messages/<id>?$select=...` (body requested as HTML, converted to Markdown)
- `mail thread`: `GET /me/messages?$filter=conversationId eq '<id>'&$select=...&$top=N` (no `$orderby`; sorted client-side)
- `mail search`: `GET /me/messages?$search="<query>"&$select=...&$top=N` with `ConsistencyLevel: eventual` header
- Attachment list (for `mail show` hints): `GET /me/messages/<id>/attachments?$select=id,name`
- `mail move`: `POST /me/messages/<id>/move` with `{"destinationId": "<folder>"}` — well-known aliases resolved via `wellKnownFolderID` map before the request is issued
