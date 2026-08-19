# mail

Browse your Outlook inbox and sent items. Subcommands: `list`, `sent`, `show`, `thread`, `search`, `move`, `folders`.

## Usage

```
teamscli mail list    [--in <folder>] [--since <date>] [--before <date>] [--unread] [--limit N] [--cursor <url>] [--json] [--orig-id] [--profile <p>]
teamscli mail sent    [--since <date>] [--before <date>] [--limit N] [--cursor <url>] [--json] [--profile <p>]
teamscli mail show    <ref> [--html] [--threaded] [--json] [--profile <p>]
teamscli mail thread  <ref> [--limit N] [--cursor <url>] [--json] [--profile <p>]
teamscli mail search  <keywords...> [--from <addr>] [--in <folder>] [--unread] [--limit N] [--json] [--profile <p>]
teamscli mail move    <ref> --to <folder> [--json] [--orig-id] [--profile <p>]
teamscli mail folders [--hidden] [--parent <folder>] [--recursive] [--json] [--orig-id] [--profile <p>]
```

Where `<ref>` is one of:

| Form | Resolves to |
|---|---|
| `mail:<8hex>` | A single message via the `KindMail` short-ID cache |
| `mail:<nativeId>` | Same, bypassing the cache (Exchange item IDs are long base64-ish strings) |
| `thread:<8hex>` | All messages in one conversation; short ID is `sha256(conversationId)[:4]` |
| `folder:<8hex>` | A mail folder; short ID is `sha256(nativeId)[:4]` — accepted by `--in` on `mail list` |
| `https://outlook.office.com/mail/inbox/id/<urlencoded>` | Outlook Web deeplink — auto-parsed |

`teamscli read mail:<ref>` and `teamscli read thread:<ref>` route to `mail show` / `mail thread` respectively.

## Flags

### `mail list`

| Flag | Default | Description |
|---|---|---|
| `--in <folder>` | *(inbox)* | List messages in a specific folder. Accepts: well-known English alias (`inbox`, `archive`, `sent`, `drafts`, etc.), `folder:<8hex>` short ID from `mail folders` output, or a raw Graph folder ID. |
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
| `--to <folder>` | *(required)* | Destination folder. Accepts well-known English aliases (`inbox`, `archive`, `deleted`, `junk`, `spam`, `drafts`, `sent`), a `folder:<8hex>` short ID from `mail folders` output, or a raw Graph folder ID. |
| `--json` | false | Emit the moved message as a single JSON object |
| `--orig-id` | false | Use full native IDs in the returned drill-down hint |
| `--profile` | *(default profile)* | Credential profile to use |

Well-known folder aliases are resolved locale-independently via Graph well-known IDs. For custom/user-created folders, pass the raw Graph folder ID or a `folder:<8hex>` short ID from `mail folders` output.

**Important:** Graph moves a message by creating a new copy in the destination and deleting the original. The message's native ID changes. The old `mail:<ref>` is immediately invalid after a successful move; use the new ref returned in the output. The local ID cache is updated automatically: the stale entry is evicted and the new ID is inserted.

### `mail folders`

| Flag | Default | Description |
|---|---|---|
| `--hidden` | false | Include hidden system folders (e.g. Conversation History, Sync Issues) |
| `--parent <folder>` | *(none)* | List the immediate children of one folder. Accepts a well-known English alias (`inbox`, `archive`, etc.), a `folder:<8hex>` short ID, or a raw Graph folder ID. Mutually exclusive with `--recursive`. |
| `--recursive` | false | Walk the entire folder tree and render it as an indented ASCII tree with `├──`/`└──` connectors. Bounded to 200 folders. Mutually exclusive with `--parent`. |
| `--json` | false | Emit NDJSON — one object per folder |
| `--orig-id` | false | Use native folder IDs instead of short IDs in drill-down hints |
| `--profile` | *(default profile)* | Credential profile to use |

`mail folders` always exhausts pagination internally (up to 10 pages) — no `--cursor` flag. No `--limit` flag.

## Output format

### `mail list` (inbox or any folder)

One conversation block per separator. The header reflects the active folder:
- No `--in` flag → `Inbox · N conversation(s)`
- `--in archive` (well-known alias) → `Folder: archive · N conversation(s)`
- `--in folder:1a2b3c4d` (short ID) → `Folder: folder:1a2b3c4d · N conversation(s)`

```
Inbox · 3 conversation(s)

────────────────────────────────────────────────────────────────────────
● Q3 Release Approval Request
  Alice Smith <alice.smith@contoso.com>
  Mon, 01 Jun 2026 18:47
  → teamscli mail show mail:a1b2c3d4
  → teamscli mail thread thread:5c8e9f02

────────────────────────────────────────────────────────────────────────
✓ Pre-Branch Summary Report
  Bob Jones <bob.jones@contoso.com>
  Mon, 01 Jun 2026 21:43
  → teamscli mail show mail:7e1f2a90
```

Markers: `●` = unread, `✓` = read. Every row always emits a `mail show` hint. The `mail thread` hint is only emitted when the page-level dedup found more than one message from the same conversation in the current result window (`ThreadCount > 1`). Because the inbox query fetches the newest message per conversation, most rows will show only the `mail show` hint; the thread hint appears when multiple messages from the same thread happened to land on the same page.

When paginating with `--in`, the next-page hint reconstructs the flag:

```
→ teamscli mail list --in archive --cursor cursor:a1b2c3d4
```

### `mail sent`

Output format is identical to `mail list` except the header reads `Sent Items`:

```
Sent Items · 2 conversation(s)

────────────────────────────────────────────────────────────────────────
✓ Re: Project sync
  alice.smith@contoso.com
  Fri, 20 Jun 2026 09:12
  → teamscli mail show mail:b3c4d5e6

────────────────────────────────────────────────────────────────────────
✓ Meeting tomorrow?
  alice.smith@contoso.com
  Thu, 19 Jun 2026 17:44
  → teamscli mail show mail:f7a8b9c0
```

Drill-down hints (`mail show`, `mail thread`) and deduplication behavior are identical to `mail list`. JSON schema is also identical (see `mail list --json` below).

### `mail show` (single message)

Full header block followed by the Markdown body:

```
────────────────────────────────────────────────────────────────────────
● Subject line
From:    Alice Smith <alice.smith@contoso.com>
To:      Bob Jones <bob.jones@contoso.com>, Carol Chen <carol.chen@contoso.com>
Cc:      Carol Chen <carol.chen@contoso.com>, ... (N more)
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
From:    Alice Smith <alice.smith@contoso.com>
To:      Bob Jones <bob.jones@contoso.com>
Date:    Mon, 01 Jun 2026 18:47:33 CEST

[New message content only — quoted reply chains stripped]

────────────────────────────────────────────────────────────────────────
[2/3] ● Re: Original Subject
From:    Bob Jones <bob.jones@contoso.com>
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

### `mail folders`

Top-level listing — one folder per line, counts aligned, subfolder count shown when non-zero:

```
Mail folders · 5 folder(s)

Inbox                       42 total   8 unread  3 subfolder(s)  (id: folder:ec6c3175)
Archive                    118 total   0 unread                  (id: folder:1a2b3c4d)
Drafts                       2 total   0 unread                  (id: folder:5e6f7a8b)
Junk Email                   0 total   0 unread                  (id: folder:9c0d1e2f)
Sent Items                  87 total   0 unread                  (id: folder:3f4a5b6c)

To list messages in a folder:
  → teamscli mail list --in folder:ec6c3175  # Inbox

To list a folder's subfolders:
  → teamscli mail folders --parent folder:ec6c3175  # Inbox

To list the entire folder tree:
  → teamscli mail folders --recursive
```

All four columns (name, total, unread, id) are aligned to the widest value in the current result set. The subfolder column is padded to keep `(id:…)` aligned across rows.

With `--orig-id`, `folder:<shortId>` in hints is replaced by `folder:<nativeGraphId>`.

Hidden system folders (e.g. `Conversation History`, `Sync Issues`) are omitted by default; pass `--hidden` to include them.

#### `mail folders --parent <folder>`

Lists the immediate children of the given folder:

```
Child folders of folder:ec6c3175 · 3 folder(s)

Work                        12 total   9 unread  2 subfolder(s)  (id: folder:a4deb2b8)
Personal                   148 total   4 unread                  (id: folder:8fdfd8eb)
Archive                      3 total   0 unread                  (id: folder:9a956bb1)

To list messages in a folder:
  → teamscli mail list --in folder:a4deb2b8  # Work

To list a folder's subfolders:
  → teamscli mail folders --parent folder:a4deb2b8  # Work

To list the entire folder tree:
  → teamscli mail folders --recursive
```

#### `mail folders --recursive`

Walks the full folder tree (pre-order, depth-first). Uses `├──`/`└──` connectors; counts and id right-aligned to a fixed column:

```
Mail folder tree · 8 folder(s)

Inbox                          42 total   8 unread  id: folder:ec6c3175
├── Work                       12 total   9 unread  id: folder:a4deb2b8
│   ├── Q1                      4 total   2 unread  id: folder:b1c2d3e4
│   └── Q2                      8 total   7 unread  id: folder:c2d3e4f5
└── Personal                  148 total   4 unread  id: folder:8fdfd8eb
Archive                       118 total   0 unread  id: folder:1a2b3c4d
Drafts                          2 total   0 unread  id: folder:5e6f7a8b
Sent Items                     87 total   0 unread  id: folder:3f4a5b6c
```

Tree mode omits subfolder counts and per-folder list hints. Capped at 200 folders; a truncation note is appended if the cap is reached.

## Quote-stripping (threaded mode)

Applied only to `mail show --threaded`, `mail thread`, and the `body` field in `--json` output of those commands.

The body is cut at the first line matching any of these patterns (case-insensitive):

| Pattern | Example |
|---|---|
| `^From:\s` | `From: Alice Smith <alice.smith@contoso.com>` |
| `^\*\*From:\*\*` | `**From:** Alice Smith <alice.smith@contoso.com>` (Outlook bold reply header after HTML→Markdown) |
| `^On .* wrote:` | `On Mon, Jun 1, 2026 at 10:00 AM Alice Smith wrote:` |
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
{"id":"AAMkAGM...","short_id":"mail:a1b2c3d4","conversationId":"AAQkAGM...","conversation_short_id":"thread:5c8e9f02","subject":"Subject","from":{"name":"Alice Smith","address":"alice.smith@contoso.com"},"receivedDateTime":"2026-06-01T16:47:33Z","isRead":false,"hasAttachments":false,"bodyPreview":"Hi there...","threadCount":1}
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

### `mail folders --json`

One object per folder, no `_pagination` trailer (pagination exhausted internally):

| Field | Type | Notes |
|---|---|---|
| `id` | string | Native Graph folder ID (opaque Exchange string) |
| `short_id` | string | `folder:<8hex>` |
| `ref` | string | `folder:<8hex>` (or `folder:<nativeId>` with `--orig-id`) — pass directly to `--in` or `--parent` |
| `displayName` | string | Folder display name |
| `totalItemCount` | int | Total messages in folder |
| `unreadItemCount` | int | Unread message count |
| `childFolderCount` | int | Number of immediate child folders (0 if flat) |
| `depth` | int | Depth in the folder tree (0 = top-level). Omitted (`omitempty`) in default and `--parent` mode; always present in `--recursive` mode. |

Default / `--parent` mode example:
```json
{"id":"AAMkAGM...","short_id":"folder:ec6c3175","ref":"folder:ec6c3175","displayName":"Inbox","totalItemCount":42,"unreadItemCount":8,"childFolderCount":3}
{"id":"AAMkAGM...","short_id":"folder:1a2b3c4d","ref":"folder:1a2b3c4d","displayName":"Archive","totalItemCount":118,"unreadItemCount":0,"childFolderCount":0}
```

`--recursive` mode example (includes `depth`):
```json
{"id":"AAMkAGM...","short_id":"folder:ec6c3175","ref":"folder:ec6c3175","displayName":"Inbox","totalItemCount":42,"unreadItemCount":8,"childFolderCount":3,"depth":0}
{"id":"AAMkAGM...","short_id":"folder:a4deb2b8","ref":"folder:a4deb2b8","displayName":"Work","totalItemCount":12,"unreadItemCount":9,"childFolderCount":2,"depth":1}
{"id":"AAMkAGM...","short_id":"folder:b1c2d3e4","ref":"folder:b1c2d3e4","displayName":"Q1","totalItemCount":4,"unreadItemCount":2,"childFolderCount":0,"depth":2}
```

## Drill-down hints

| Command | Hints emitted |
|---|---|
| `mail list` row | `→ teamscli mail show mail:<8hex>` always; `→ teamscli mail thread thread:<8hex>` only when `ThreadCount > 1` (multiple messages from same thread on same page) |
| `mail show` footer | `→ teamscli mail thread thread:<8hex>` (always) |
| `mail show` with attachments | `→ teamscli mail attachment mail:<8hex>:<idx>   <filename>` |
| `mail thread` rows | None (already inside the thread) |
| `mail search` rows | `→ teamscli mail show mail:<8hex>` |
| `mail move` | `→ teamscli mail show mail:<8hex>` (new ref of moved copy) |
| `mail folders` (default/`--parent`) | `→ teamscli mail list --in folder:<8hex>  # <name>` (first folder only); `→ teamscli mail folders --parent folder:<8hex>  # <name>` (first folder with children); `→ teamscli mail folders --recursive` |
| `mail folders --recursive` | No hints (tree mode) |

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
- `mail list --in`: folder value resolved via `resolveMailFolder` (well-known alias → Graph ID; `folder:<8hex>` → cache lookup; raw ID → passthrough); unknown short IDs return an error before any API call
- `mail folders` (default): `GET /me/mailFolders?$select=id,displayName,totalItemCount,unreadItemCount,childFolderCount&$top=100[&includeHiddenFolders=true]`; follows `@odata.nextLink` up to 10 pages
- `mail folders --parent <id>`: `GET /me/mailFolders/<id>/childFolders?$select=...&$top=100`; same pagination; parent resolved via `resolveMailFolder`
- `mail folders --recursive`: top-level via `ListFolders`; then `GET /me/mailFolders/<id>/childFolders` for each folder where `childFolderCount > 0`; pre-order DFS; capped at 200 total folders (`MaxWalkFolders`)
