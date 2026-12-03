# search

Search for users, teams, channels, chats, or messages.

**Without a mode flag**, positional keyword arguments are passed to the Substrate full-text search API, returning ranked results across all DMs, group chats, and channels. KQL operators are supported (see below).

**With a mode flag** (`--users`, `--teams`, `--channels`, `--chats`), keywords are the flag value, not positional arguments. User lookup merges Graph and Teams Plane A; the other directory modes use their documented source.

Mode flags are mutually exclusive; specifying more than one is an error.

## Usage

```
teamscli search <keywords>...
teamscli search <keywords>... --in <ref>
teamscli search <keywords>... --surface chat|channel
teamscli search --users <query>
teamscli search --teams <query>
teamscli search --channels <query> [--team <teamId>]
teamscli search --chats <query>
```

## Flags

| Flag | Type | Description |
|---|---|---|
| `--in <ref>` | string | Scope message search to a specific chat or channel. Post-filters results by `ConvID`; accepts `chat:<id>` or `team:<teamId>/channel:<channelId>`. |
| `--since <date>` | string | Only return results on or after this date. Accepts the same formats as `history --since`. Applied client-side after the server response. |
| `--before <date>` | string | Only return results on or before this date. |
| `--limit N` | int | Page size (default 25; `--users` defaults to 10 unless this flag is explicitly set). |
| `--cursor N` | int | Pagination offset for the next page. Supply the `next_offset` value from a previous `--json` response. |
| `--surface chat\|channel` | string | Restrict to chat or channel results only. |
| `--users <query>` | string | Same two-source directory lookup and output as `teamscli people`. |
| `--teams <query>` | string | Match joined teams by display name (case-insensitive substring). |
| `--channels <query>` | string | Match channels by display name across all joined teams. |
| `--team <teamId>` | string | Restrict `--channels` search to a single team; accepts `team:<shortId>` or native GUID. |
| `--chats <query>` | string | Match chats by display name or topic (case-insensitive substring). |
| `--orig-id` | bool | Use native IDs in drill-down hints instead of short IDs. |
| `--json` | bool | Emit NDJSON output (one object per line). |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile). |

`--team` is only meaningful with `--channels`. Without it, all joined teams are scanned.

## KQL operators (keyword search)

KQL operators are passed verbatim to the Substrate server:

| Operator | Example | Effect |
|---|---|---|
| `from:<email>` | `from:alice.smith@contoso.com sprint` | Filter by sender email address |
| `sent:>=<date>` | `sprint sent:>=2026-01-01` | Messages on or after a date (ISO format) |
| `sent:today` | `budget sent:today` | Messages from today |
| `in:<name>` | `deploy in:general` | Scope to channel or chat name |
| `hasattachment:true` | `report hasattachment:true` | Messages with file attachments |
| `"Display Name"` | `"Alice Smith"` | @-mention search |
| `NOT` | `sprint NOT from:bot@contoso.com` | Exclude results |

The keyword string is passed verbatim (with `AND NOT (isClientSoftDeleted:TRUE)` appended internally to filter deleted messages). Combine multiple operators in one query: `from:alice.smith@contoso.com sprint sent:>=2026-01-01`.

## Modes

### Keyword search (default, no mode flag)

Passes keywords to the Substrate full-text search API (`POST https://substrate.office.com/searchservice/api/v2/query`). Returns ranked results across all Teams DMs, group chats, channel posts, and meeting chats the user has access to.

Requires a valid Plane A token. Run `teamscli auth reauth` if the command returns `Plane A not available`.

Each result emits a `→ teamscli read <ref>` drill-down hint pointing directly at the matching message.

```
[chat] Alice Smith (alice.smith@contoso.com)  2026-05-15 10:22
  Trip team also has sprint ceremony today.
  → teamscli read chat:979ab989:1777969806674

[channel] Carol Chen (carol.chen@contoso.com)  2026-03-10 09:01
  Moved to Nov and Sprint Candidates
  → teamscli read channel:1bffa9b5:1741600201494

— 2 of 4087 results shown. For next page:
  teamscli search sprint --cursor 2
```

**`--in <ref>`:** Fetches a full page from Substrate and post-filters the results to the specified conversation ID. Use this to scope results to one chat or channel you already have a ref for.

```sh
teamscli search "deploy" --in chat:ec6c3175
teamscli search "deploy" --in team:e10a8b3d/channel:5517cd71
```

**`--surface chat|channel`:** Post-filters results to the specified surface. Channel results have a `ClientConversationId` ending in `@thread.tacv2` or `@thread.skype`; chat results are everything else.

### `--users` — directory user search

Runs Graph `/users?$search=` and Teams Plane A `searchV2` concurrently and
always merges by AAD object ID. `searchV2` contributes Teams relevance, aliases,
and organization-specific identifiers; Graph contributes robust display-name,
mail, and UPN matching. Non-user Plane A rows are dropped. Exact matches come
first, then whole-word matches (`smith` ranks "Smith, Alice" above "Smithers"),
then the rest; within each group shared hits keep Plane A order, then
Plane-A-only, then Graph-only (details in `docs/people.md`). A Plane A failure
or 10-second timeout prints one warning and continues with Graph.

The default limit is 10. An explicit `--limit N` is respected. This is the same
lookup and formatter as `teamscli people`.

Plain text: one line per user — display name, UPN, email, and `[job title · department]` when known. Each result emits:
```
  → teamscli read user:<8hex>
```

### `--teams` — team name search

Fetches all joined teams via `/me/joinedTeams` and filters client-side by case-insensitive substring. Each match emits:
```
  → teamscli channels list --team team:<8hex>
```

### `--channels` — channel name search

Without `--team`: lists all channels in every joined team and filters client-side. Teams that return errors are silently skipped. Each match emits:
```
  → teamscli history channel:<8hex>
```

With `--team <id>`: only that team's channels are fetched, which is significantly faster.

### `--chats` — chat search

Performs a full scan across every conversation the signed-in user participates in — group chats, 1:1 DMs, and meeting chats; channel threads are excluded. Match is case-insensitive substring against the chat topic plus every member's display name. Matches are listed most recent first, at most `--limit` (default 25).

The full-scan path uses the Plane A `chatsvc` endpoint (`/api/chatsvc/<region>/v1/users/ME/conversations?pageSize=500`). It follows up to 20 pages (10,000 conversations, including channels and system streams) and logs a warning if it stops at that limit. Accounts with thousands of meeting chats take several seconds (~10 s for ~4,000 conversations). All conversations walked (matched or not) are upserted into the local id cache as a side effect, so a subsequent `teamscli id chat:<short>` resolves without a network call.

Profiles without a Plane A token fall back to the most recent 20 chats (via Graph `/me/chats?$top=20`) and emit a warning to stderr. Run `teamscli auth reauth` to acquire a Plane A token and enable full-scan.

If no chat matches, plain-text output is `no chats match "<query>" (N searched)` where N is the total count inspected. In `--json` mode a `{"_meta": {"matched": 0, "scanned": N, "source": "planea"|"graph"}}` trailer is emitted instead.

When more chats match than `--limit`, plain text ends with `— N of M matching chats shown (most recent first); narrow the query or raise --limit` and JSON ends with `{"_meta": {"matched": M, "shown": N, "scanned": S, "source": "planea"}}`.

Matching chats emit:
```
  → teamscli history chat:<8hex>
```

## Output format

### Plain text

**Keyword search:** one block per result, sorted by server relevance/recency. Each block shows surface, sender, timestamp, hit snippet, and a `→ teamscli read <ref>` drill-down hint. A "next page" hint is appended when `has_more` is true.

**Directory modes (`--users`, `--teams`, `--channels`, `--chats`):** compact listing with drill-down hints. Example (`--users`):

```
Alice Smith  alice.smith@contoso.com
    → teamscli read user:c94894b7
Bob Jones  bob.jones@contoso.com  [Engineering Manager · Platform]
    → teamscli read user:ec6c3175

[exit:0 | 312ms]
```

### JSON mode (`--json`)

One NDJSON object per result. No `[exit:N | Xms]` footer in JSON mode.

## JSON schema

### Keyword search (message results)

```jsonc
{
  "ref":      "chat:979ab989:1777969806674",  // teamscli ref — pass to `teamscli read`
  "surface":  "chat",                          // "chat" | "channel"
  "from":     "Alice Smith (alice.smith@contoso.com)",
  "summary":  "Trip team also has sprint ceremony today.",  // HTML-stripped snippet
  "dateTime": "2026-05-05T08:30:06Z"           // RFC 3339
}
```

**Pagination trailer** (emitted as the last line when more results exist):

```jsonc
{"_pagination": {"has_more": true, "total": 4087, "offset": 0, "returned": 25, "next_offset": 25}}
```

When `has_more` is `false` the trailer is still emitted:

```jsonc
{"_pagination": {"has_more": false, "total": 3, "offset": 0, "returned": 3}}
```

Pass `next_offset` as `--cursor` to retrieve the next page.

#### Pagination schema

| Field | Type | Notes |
|---|---|---|
| `has_more` | bool | Whether more results exist beyond this page |
| `total` | int | Approximate total result count across all pages |
| `offset` | int | The `--cursor` value used for this request |
| `returned` | int | Number of results on this page (after any `--in`/`--surface` post-filters) |
| `next_offset` | int | Value to pass as `--cursor` for the next page; omitted when `has_more` is false |

### `--users`

```jsonc
{
  "id":                "3190489e-8850-4088-b039-297f1ca3be51",
  "short_id":          "user:c94894b7",
  "displayName":       "Alice Smith",
  "userPrincipalName": "alice.smith@contoso.com",
  "mail":              "alice.smith@contoso.com",
  "jobTitle":          "Senior Engineer",
  "department":        "Platform"
}
```

### `--teams`

```jsonc
{
  "id":          "3190489e-8850-4088-b039-297f1ca3be51",
  "short_id":    "team:e10a8b3d",
  "displayName": "Platform Engineering"
}
```

### `--channels`

```jsonc
{
  "channelId":   "19:abc123def456789012345678901234ab@thread.skype",
  "short_id":    "channel:5517cd71",
  "displayName": "General",
  "teamId":      "3190489e-8850-4088-b039-297f1ca3be51",
  "ref":         "channel:5517cd71"
}
```

### `--chats`

```jsonc
{
  "id":          "19:aaaabbbb-1111-2222-3333-444455556666_ccccdddd-5555-6666-7777-888899990000@unq.gbl.spaces",
  "short_id":    "chat:ec6c3175",
  "displayName": "Alice Smith, Bob Jones",
  "chatType":    "oneOnOne",
  "ref":         "chat:ec6c3175"
}
```

## Examples

```sh
# Full-text search across all chats and channels
teamscli search "sprint planning"

# KQL: filter by sender
teamscli search "from:alice.smith@contoso.com budget"

# KQL: recent messages only
teamscli search "deploy" --since 30d

# KQL: channel-only results
teamscli search "deploy" --surface channel

# Scope to one known chat
teamscli search "trip agent" --in chat:46fe4bf4

# Paginate results in JSON mode
teamscli search "release" --json --limit 25
teamscli search "release" --json --limit 25 --cursor 25

# Directory modes
teamscli search --users alice
teamscli search --teams "platform"
teamscli search --channels general --team team:e10a8b3d
teamscli search --chats onboarding

# JSON output for scripting
teamscli search --users alice --json | jq .userPrincipalName
```

## Implementation

- `cmd/search.go` — `NewSearchCmd`, `searchMessages`, `searchUsers`, `searchTeams`, `searchChannels`
- `cmd/userlookup.go` — concurrent Graph + Plane A user lookup and merge
- `cmd/search_chats.go` — `searchChats`, `searchChatsPlaneA`, `searchChatsGraph`, `convDisplayName`, `convHaystack`
- `internal/planea/search.go` — `Search`, `SearchResult`, `SearchOpts`, `SearchResults`; Substrate HTTP call, UUID generation, HTML stripping, ref construction
- `internal/planea/client.go` — `isSubstrate` classifier; Substrate routing in `doRaw` (scope `ScopeSubstrate`, base `https://substrate.office.com`, Origin `https://teams.microsoft.com`)
- `internal/planea/tokens.go` — `ScopeSubstrate = "https://substrate.office.com/.default openid profile offline_access"`
- `internal/graph/people.go` — `SearchUsers` (`$search` with consistency header)
- `internal/planea/profile.go` — `SearchUsers` (`searchV2`)
- `internal/graph/teams.go` — `ListTeams`, `ListChannels`
- `internal/graph/chats.go` — `ListChats`

**Substrate API contract.** The Substrate search request must include:
- `scenario.Name` — required field; value `"powerbar"`.
- `cvid` / `logicalId` — UUID-format strings (RFC 4122 v4). A request with non-UUID values returns HTTP 400 `"Scenario Name must be specified"`.
- `contentSources: ["Teams"]` — restrict to Teams messages (Exchange content requires a separate entity request).
- `AND NOT (isClientSoftDeleted:TRUE)` appended to `queryString` — filters soft-deleted messages server-side.

**`--in` semantics.** `--in <ref>` is a **client-side post-filter** on the `ConvID` field of each result. The Substrate API does not natively accept a thread-scoped search parameter; the filtering happens after the page is fetched. This means `--in` consumes a full page of results and may return fewer items than `--limit` in a single call.
