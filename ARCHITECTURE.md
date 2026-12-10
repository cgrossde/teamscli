# teamscli Architecture

## Overview

`teamscli` is built around two strictly separated layers. The boundary between them is a logical necessity, not a style choice.

```
┌─────────────────────────────────────────────┐
│  Layer 2: Presentation Layer                │  ← Serves LLM constraints
│  Overflow | Metadata footer | stderr attach  │
├─────────────────────────────────────────────┤
│  Layer 1: Execution Layer                   │  ← Pure Microsoft Graph semantics
│  Command routing | API calls | raw output   │
└─────────────────────────────────────────────┘
```

---

## Why Two Layers

Two hard constraints of LLM callers drive the need for a presentation layer:

**Constraint A: Finite context window.** Every token costs inference budget. Large outputs push earlier conversation out of the context window — the agent forgets. A 10MB API response doesn't just waste budget; it degrades reasoning quality on everything else in the window.

**Constraint B: LLMs process only text.** Structured but oversized text produces the same degradation. An agent receiving 5,000 lines of message history cannot effectively attend to the first 200 lines of the same conversation.

If you address these constraints inside the execution layer, you corrupt the output. Truncating a channel history response before returning it is fine in isolation. Truncating it _mid-processing_ in a composed pipeline breaks composition. The only correct position for presentation transforms is **after** execution completes.

---

## Layer 1: Execution

**Responsibility:** Talk to Microsoft Graph. Return raw results.

- Routes subcommands to Microsoft Graph API calls
- Handles authentication (PKCE token exchange + silent refresh from Keychain)
- Captures full API responses — no truncation, no annotation
- Captures errors and exit status
- Returns raw output upward to Layer 2 as `(string, error)`

Layer 1 has no knowledge of LLM constraints. It does not truncate. It does not annotate. It does not format for readability. It executes and returns.

**Files:**
- `internal/graph/` — Microsoft Graph API client (auth, chats, teams, messages, calendar, meetings, people, presence, activity)
- `cmd/` — subcommand routing

---

## Layer 2: Presentation

**Responsibility:** Transform Layer 1 output for safe, efficient LLM consumption.

Applied after execution completes. Never touches execution logic.

### Mechanism A: Overflow Mode

If output exceeds 200 lines or 50KB:

1. Truncate to first 200 lines (rune-safe — no broken UTF-8)
2. Write full output to `/tmp/teamscli-output-{n}.txt`
3. Append overflow notice with `grep`/`tail` hints

```
[first 200 lines]

--- output truncated (1420 lines, 89.4KB) ---
Full output: /tmp/teamscli-output-3.txt
Explore: cat /tmp/teamscli-output-3.txt | grep <pattern>
         cat /tmp/teamscli-output-3.txt | tail 100
```

The agent already knows `grep`, `head`, `tail`. Overflow mode converts a context problem into a navigation skill the agent already has.

### Mechanism B: Metadata Footer

After execution, append to every response:

```
[exit:0 | 1.2s]
```

- Exit code using Unix convention (0 = success, non-zero = failure)
- Duration in human-readable form

The footer is **always present**, including on success. The agent internalises these signals over a conversation. Inconsistent output format means every call feels like the first.

The footer is appended to final output only — never inside a composed pipeline where it would appear as data.

### Mechanism C: stderr Attachment

On any non-zero exit:

```
[stdout content if any]
[stderr] reason for failure here
[exit:1 | 3ms]
```

**Never drop stderr.** The most common mistake is discarding stderr when stdout has content. This is catastrophically wrong for agents: the agent receives "it failed" with no information about why, and retries blindly.

---

## Authentication Flow

```
internal/graph/auth.go  ← PKCE token exchange, silent refresh, Keychain storage
internal/keychain/      ← macOS Keychain: save/load/delete/list credentials
```

`auth login` opens the user's default browser to the AAD authorization endpoint. AAD handles SSO, MFA, and conditional access. After the user authenticates, AAD redirects to an ephemeral `http://localhost:<port>/callback` server spawned by the CLI, which captures the authorization code. The CLI then performs a headless token exchange (POST to `/token`) to obtain an `access_token` and `refresh_token`.

| Property | Value |
|---|---|
| `client_id` | `14d82eec-204b-4c2f-b7e8-296a70dab67e` (Microsoft Graph PowerShell public client; pre-consented for delegated read scopes in most tenants — no app registration required) |
| `redirect_uri` | `http://localhost:<ephemeral>/callback` |
| Flow | PKCE auth-code |
| Scopes | Defaults: `Mail.Read Mail.ReadWrite Chat.ReadWrite Calendars.Read User.Read User.ReadBasic.All ChatMessage.Send ChannelMessage.Send Team.ReadBasic.All Channel.ReadBasic.All offline_access`. `OnlineMeetings.Read` and `OnlineMeetingTranscript.Read.All` are **opt-in** via `TEAMSCLI_CLIENT_ID`, `TEAMSCLI_TENANT_ID`, and `TEAMSCLI_SCOPES`; they are not in the compiled-in defaults, so users without admin consent can still log in. |
| `access_token` TTL | 1 hour |
| `refresh_token` TTL | ~90 days |

**Silent refresh:** On every command invocation, if the stored `access_token` is expired (or within 60s of expiry), the CLI silently exchanges the `refresh_token` for a new token pair and updates the Keychain entry. No browser interaction is needed.

**One Keychain item per profile.** The Keychain service name is `teamscli`. Each profile (`--profile <name>`) maps to a distinct Keychain item, allowing multiple tenant/account configurations without credential collision.

---

## Entity Model

### ER Diagram

```
            Tenant ── Team ── Channel ──┐
                                        │
            User ── Chat ──────── ChatMessage ── Reply
              │      │              │  ├── Reaction
              │      ├── Person     │  └── Attachment
              │
              ├── CalendarEvent ── OnlineMeeting ── Transcript
              │                          ├── Recording
              │                          └── (backed by Chat)
              │
              ├── MailMessage ── MailThread (conversationId grouping)
              │      └── MailAttachment
              │
              └── Presence
```

### Entity Glossary

| Entity | Graph identity | What it is | Notes |
|---|---|---|---|
| **User** | AAD user object id (GUID) + UPN/email + MRI `8:orgid:<guid>` | The acting principal (`/me`) and other people | MRI is the form used in Teams chat references; UPN/email is the form used in Outlook |
| **Tenant** | AAD directory id (GUID) | The org the user belongs to | One per profile in v1; multi-tenant deferred |
| **Team** | Group id (GUID) | A collection of channels owned by an M365 group | Distinct from a "team" in the colloquial sense — it's a physical container |
| **Channel** | Channel id (`19:<hash>@thread.tacv2`) | A topic-scoped conversation inside a Team | Types: `standard`, `private`, `shared` |
| **Chat** | Chat id (`19:<hash>@unq.gbl.spaces` or `19:<userid>_<userid>@unq.gbl.spaces`) | A non-channel conversation: 1:1 DM, group chat, or the chat backing a meeting | `chatType`: `oneOnOne`, `group`, `meeting` |
| **ChatMessage** | Message id (numeric string ms-since-epoch + suffix) | A top-level post, in either a Chat or a Channel | Same Graph type for both surfaces; differs in container path |
| **Reply** | ChatMessage with `replyToId` set | Threaded reply — only exists in Channels (Chats are flat) | Returned via `/teams/{}/channels/{}/messages/{}/replies` |
| **Reaction** | Inline on ChatMessage | Emoji reactions | Read-only over Graph; write requires beta endpoint and is unreliable |
| **Attachment** | Inline on ChatMessage | Files (SharePoint links), adaptive cards, message references | Files are SharePoint URLs — surfaced as URL, not downloaded in v1 |
| **CalendarEvent** | Event id (Outlook) | Outlook calendar entry | `isOnlineMeeting=true` links it to an `OnlineMeeting` |
| **OnlineMeeting** | Meeting id | Teams meeting object | Has `joinWebUrl`, organizer, optional Chat (`chatInfo.threadId`), transcripts, recordings |
| **Transcript** | Transcript id | WebVTT speech-to-text of a past meeting | Available a few minutes after meeting ends; requires `OnlineMeetingTranscript.Read.All` |
| **MeetingRecording** | Recording id | mp4 link (SharePoint) | Read URL only in v1 |
| **Presence** | Inline on User | `availability` (Available/Busy/Away/DoNotDisturb) + `activity` | Read-only via Graph; setting presence requires Trouter |
| **Person** | Email / MRI | A directory user referenced but not necessarily managed | Lookup by email via `/users/{upn}`; search merges Graph `/users?$search=` and Plane A `searchV2` |
| **MailMessage** | Exchange item ID (opaque base64 string) | One Outlook email message | Fetched via `/me/messages/{id}`; body converted to Markdown; attachments via `/me/messages/{id}/attachments` |
| **MailThread** | conversationId (opaque base64 string) | A full email conversation (all messages sharing a `conversationId`) | Fetched via `/me/messages?$filter=conversationId eq '...'`; sorted oldest → newest client-side |

---

## Key Relationships

- **Channels live in Teams; Chats don't.** A Channel always has a parent Team. A Chat does not.
- **Meetings are Chats too.** When you join a Teams meeting, the in-meeting chat is a regular `Chat` with `chatType=meeting`. The meeting object itself (`OnlineMeeting`) is separate but references the same chat thread id.
- **Calendar lives in Outlook, not Teams.** All calendar and meeting data flows through `/me/events`, `/me/calendarView`, and `/me/onlineMeetings`. There is no "Teams calendar" — the Teams app shows your Outlook calendar.
- **Replies only exist in Channels.** Direct/group chats are flat: every message is top-level. Channel messages can have replies (one level deep — Teams flattens deeper threads).
- **Identifiers are not interchangeable.** A `chat.id` cannot be used as a `channel.id` and vice versa. CLI commands accept a unified `<ref>` form but route by prefix (`19:...@thread.tacv2` → channel, `19:...@unq.gbl.spaces` → chat).

---

## `<ref>` Syntax

Every list-shaped command emits `→ teamscli read <ref>` lines so the agent can drill in without constructing IDs by hand.

| Form | Resolves to |
|---|---|
| `chat:<chatId>` | A whole chat (DM/group/meeting). `<chatId>` is a native ID or `chat:<8hex>` short ID. |
| `chat:<chatId>:<messageId>` | One chat message |
| `channel:<channelId>` | A whole channel. `<channelId>` is a native ID or `channel:<8hex>` short ID; team ID resolved from cache. |
| `channel:<channelId>:<messageId>` | One channel post (team ID from cache) |
| `channel:<channelId>:<messageId>:<replyId>` | One reply in a channel thread |
| `team:<teamId>/channel:<channelId>` | A whole channel (native IDs; still accepted, no longer emitted) |
| `team:<teamId>/channel:<channelId>:<messageId>` | One channel post (native IDs) |
| `team:<teamId>/channel:<channelId>:<messageId>:<replyId>` | One reply (native IDs) |
| `team:<teamId>` | A team (standalone; used for `--team` flag) |
| `event:<eventId>` | A calendar event. Accepts `meeting:<8hex>` short ID. |
| `meeting:<meetingId>` | An online meeting |
| `transcript:<meetingId>:<transcriptId>` | A meeting transcript |
| `user:<upn-or-email>` | A directory user. Accepts `user:<8hex>` short ID (resolves to UPN). |
| `mail:<id>` | One Outlook email message. Accepts `mail:<8hex>` short ID (resolves to native Exchange item ID). |
| `https://teams.microsoft.com/l/...` | Teams deeplink — auto-parsed to one of the Teams forms above |
| `https://outlook.office.com/mail/inbox/id/...` | Outlook Web deeplink — auto-parsed to `mail:<id>` |
| `blob:<8hex>` | A downloaded inline image or SharePoint attachment; resolved via the blob_map table in `ids.db` |
| `folder:<8hex>` | A mail folder short ID. Not a `read` ref — passed as a flag value to `--in` on `mail list` or `--to` on `mail move`. Resolved via the `KindFolder` cache entry populated by `mail folders`. |
| `https://*.sharepoint.com/...` | A SharePoint or OneDrive file; resolved via the browser-session shares-API path. Cache key is the URL with recipient/nonce query params stripped. |
Ref parsing lives in `internal/graph/refs.go`. Deeplinks are normalised at parse time; the rest of the codebase sees only typed ref structs.

Short IDs are `<kind>:<8hex>` strings written into all output by default. They resolve to native IDs via the local cache at `~/.config/teamscli/<profile>/ids.db`. Pass `--orig-id` to any command to use native IDs in plain-text output instead.

---

## ID Cache

Every entity returned by a list or show command is written as a side-effect into a per-profile SQLite database:

```
~/.config/teamscli/<profile>/ids.db
```

Short IDs are derived deterministically — no DB read is required to generate one:

```
short_id = hex(sha256(nativeID)[:4])   # 8 lowercase hex chars
```

All output uses `<kind>:<8hex>` form — never bare hex:

| Kind | Example short ID | Native ID shape |
|---|---|---|
| `user` | `user:c94894b7` | AAD object GUID |
| `team` | `team:e10a8b3d` | M365 group GUID |
| `channel` | `channel:5517cd71` | `19:<hash>@thread.tacv2` |
| `chat` | `chat:ec6c3175` | `19:<hash>@unq.gbl.spaces` or `19:meeting_…@thread.v2` |
| `meeting` | `meeting:3e34840a` | `AAMk…` Outlook event ID |
| `mail` | `mail:a1b2c3d4` | Native Exchange item ID (opaque base64 string) |
| `thread` | `thread:7f8e9a0b` | Native Outlook conversationId (opaque base64 string) |
| `blob` | `blob:a3f2b1c8` | `sha256("image:<objID>")[:4]` for inline images; `sha256("file:<url>")[:4]` for SharePoint attachments |
| `folder` | `folder:a1b2c3d4` | Native Graph folder ID (opaque Exchange string) from `/me/mailFolders` |

The DB is populated lazily — there is no sync command. If a short ID is not yet in the cache, the command that would have used it (e.g. `read channel:5517cd71`) returns an error directing you to run the corresponding list command first.

To look up either direction:

```
teamscli id <short-or-native-id>
teamscli id team:e10a8b3d
teamscli id 3190489e-8850-4088-b039-297f1ca3be51
```

Pass `--orig-id` to any command to suppress short IDs in plain-text output and use native Graph IDs instead. JSON output always includes both `id` (native) and `short_id` (kinded short).

**`cursor_cache`** — short pagination cursor tokens. `short_id TEXT PK`, `raw_url TEXT`, `expires_at INTEGER` (Unix seconds). 24h TTL; pruned opportunistically on each `StoreCursor` call. Accessed via `Cache.StoreCursor(raw) string` and `Cache.ResolveCursor(short) (string, error)`.

**`blob_map`** — blob metadata (URL + name) indexed by 8-hex short ID. `short_id TEXT PK`, `source TEXT` (`"image"` or `"attachment"`), `url TEXT`, `name TEXT`, `expires_at INTEGER` (Unix seconds). 30-day TTL; pruned opportunistically on each write. Populated as a side-effect by `read <message-ref>` and `history`. Accessed via `Cache.UpsertBlob(BlobMeta)` and `Cache.ResolveBlob(shortID) (BlobMeta, error)`. The actual binary bytes are stored separately in `~/.cache/teamscli/<profile>/blobs/` (managed by `internal/blobcache`); `blob_map` holds only the metadata needed to re-fetch on a cold start.

**Cache mutation:** `Cache.Upsert(Entry)` / `Cache.UpsertSilent(Entry)` write or update a row. `Cache.DeleteByNativeID(nativeID, kind)` / `Cache.DeleteByNativeIDSilent(nativeID, kind)` remove a stale entry by native ID — used by `mail move` to evict the old Exchange item ID immediately after Graph assigns a new one to the moved copy.

## Package Structure

```
teamscli/
├── main.go                         # WrapWithPresenter, errAlreadyPresented, root command
├── go.mod
├── cmd/
│   ├── auth.go                     # login/reauth/status/logout/default/refresh (Cobra tree + pure functions)
│   ├── me.go                       # print current user: UPN, display name, MRI, tenant
│   ├── teams.go                    # teams list
│   ├── channels.go                 # channels list --team
│   ├── chats.go                    # chats list [--type] [--since]
│   ├── people.go                   # directory user lookup by email/UPN/display name
│   ├── read.go                     # ref router: chat/channel/event/mail/thread/user/blob/sharepoint
│   ├── history.go                  # recent messages from a chat or channel, with pagination
│   ├── search.go                   # dispatch on --users/--teams/--channels/--chats/<keywords>
│   ├── search_chats.go             # searchChats: Plane A full-scan + Graph fallback; blob-warm side effect
│   ├── activity.go                 # @mentions, messages, and recording notifications
│   ├── calendar.go                 # calendar list/show/today/next
│   ├── meetings.go                 # meetings list/show/transcript/transcripts/recordings
│   ├── transcripts.go              # transcript ref routing, scope-aware source selection, rendering
│   ├── transcripts_acquire.go      # acquire-transcripts: date range, manifest, safe file writes
│   ├── daemon.go                   # launchd background token-refresh daemon (start/stop/status/logs)
│   ├── send.go                     # send a message to a whitelisted chat
│   ├── reply.go                    # threaded reply (channel) or new message (chat)
│   ├── id.go                       # id command: bidirectional ID cache lookup (chat/team/channel/user/meeting/blob)
│   ├── blobs.go                    # blob pipeline: identifyMessageBlobs, readBlob, resolveDownloadPath, copyFile, formatMsgMaybePrettyWithBlobs
│   ├── read_sharepoint.go          # readSharePoint: browser fetch + canonicalSharePointURL + cache reuse
│   ├── helpers.go                  # shared cacheFor / shortRef helpers
│   ├── pretty.go                   # ANSI rendering for --pretty (HTML→ANSI for Teams content)
│   ├── mail.go                     # mail list/sent/show/thread/search/attachment/move/folders subcommands
│   ├── mail_folders.go             # mail folders subcommand; mailFolderJSON formatter
│   ├── live.go                     # live command: Trouter WebSocket streaming, --in/--type filters
│   ├── setup.go                    # setup wizard: auth check + interactive skill install
│   ├── skill.go                    # installSkill / promptAndInstallSkill / uninstallSkillFile
│   ├── mail_test.go                # tests for mail subcommand flag parsing, resolveMailFolder, and allowlist rejection
│   ├── open.go                     # open command: launch Teams/Outlook native app via open -b
│   ├── open_test.go                # tests for URL construction and Outlook limitation notes
│   ├── blobs_test.go               # tests for identifyMessageBlobs and readBlob error paths
│   ├── blobs_path_test.go          # tests for resolveDownloadPath: defaults, --out dir/file, overwrite refusal, traversal sanitisation
│   ├── read_sharepoint_test.go     # tests for canonicalSharePointURL recipient/nonce stripping
│   ├── search_chats_test.go        # tests for searchChats Plane A / Graph fallback / no-results UX
│   └── read_user_test.go           # tests for renderUserText / renderUserJSON (renderer unit tests; no network)
├── internal/
│   ├── graph/
│   │   ├── auth.go                 # PKCE flow, token exchange, silent refresh
│   │   ├── token.go                # shared typed AAD token response/error decoder
│   │   ├── client.go               # *http.Client wrapper, Bearer injection, @odata.nextLink paging, idcache wiring
│   │   ├── refs.go                 # parse <ref> forms + Teams/Outlook/SharePoint deeplinks
│   │   ├── chats.go                # /me/chats, /me/chats/{id}/messages
│   │   ├── teams.go                # /me/joinedTeams, /teams/{}/channels, /teams/{}/channels/{}/messages
│   │   ├── messages.go             # shared ChatMessage type, replies, attachments, formatting
│   │   ├── calendar.go             # /me/calendarView, /me/events
│   │   ├── meetings.go             # VTT parser (ParseVTTToText, IsVTT)
│   │   ├── transcripts.go          # /me/onlineMeetings transcripts: resolve, list, download VTT
│   │   ├── transcript.go           # FindMeetingRecordingURL, FindAllMeetingRecordings, ErrNoRecording
│   │   ├── people.go               # /users/{upn}, /users?$search=; GetMe with idcache
│   │   ├── activity.go             # mentions/messages/recording aggregation from recent chats
│   │   ├── drain.go                # client-side page drain fallback for meeting chats that reject $filter
│   │   ├── html.go                 # HTML → plaintext / ANSI for Teams chat bodies
│   │   ├── mail.go                 # /me/messages, GetMessage, ListThread, SearchMessages, MoveMessage; mail formatters
│   │   ├── mail_test.go            # tests for mail formatters and pagination
│   │   ├── markdown.go             # HTML → Markdown converter (used for email bodies)
│   │   ├── markdown_test.go        # tests for HTMLToMarkdown
│   │   ├── refs_test.go              # tests for ParseRef (all ref kinds + deeplinks)
│   │   ├── refs_sharepoint_test.go   # tests for SharePoint URL ref parsing (host detection, case insensitivity)
│   │   ├── hostedcontent.go        # FetchHostedContent: Graph-hosted message attachment download
│   │   ├── hostedcontent_test.go   # tests for FetchHostedContent (httptest.Server)
│   │   └── whitelist.go            # AllowedWriteChats; IsWriteAllowed
│   ├── idcache/
│   │   ├── idcache.go              # short-ID ↔ native-ID SQLite cache; blob_map; /me response cache
│   │   ├── me_cache_test.go        # tests for GetCachedMe / SetCachedMe
│   │   └── blob_cache_test.go      # tests for UpsertBlob / ResolveBlob
│   ├── blobcache/
│   │   ├── blobcache.go              # on-disk binary blob store (~/.cache/teamscli/<profile>/blobs/); LRU eviction at 200 MiB; directory-scan fallback for unknown extensions
│   │   ├── blobcache_test.go         # tests for Put / Has / evict
│   │   └── blobcache_office_test.go  # tests for office-extension fallback scan in Has()
│   ├── browser/
│   │   ├── transcript.go             # headless Chrome automation for SharePoint transcript scrape
│   │   └── sharepoint.go             # headless Chrome automation for SharePoint file download (DLP-tolerant; bypasses tenant scope restrictions)
│   ├── daemon/
│   │   └── daemon.go               # launchd plist management, token-refresh loop
│   ├── keychain/
│   │   └── keychain.go             # macOS Keychain: save/load/delete/list credentials; serviceName="teamscli"
│   ├── planea/
│   │   ├── client.go               # Plane A HTTP client: per-host scope routing (chatsvc/CSA/MT/presence/substrate), Origin override
│   │   ├── channels.go             # Plane A channel message history fetch via CSA
│   │   ├── login.go                # Plane A PKCE login flow (separate from Graph auth)
│   │   ├── me.go                   # Plane A me-snapshot: region, MRI, channel→team map
│   │   ├── skypetoken.go           # Skype token exchange (required for chatsvc/CSA)
│   │   ├── tokens.go               # Plane A token storage and refresh; ScopeSubstrate for Substrate search
│   │   ├── activity.go             # 48:notifications feed; incremental cursor; GetNotifications
│   │   ├── cursor.go               # pagination cursor helpers for Plane A activity
│   │   ├── search.go               # Substrate full-text search: Search(), SearchResult, stripHTML, UUID gen
│   │   ├── profile.go              # FetchShortProfile, FetchOrgChart; ShortProfile + OrgChartEntry types; ErrNotFound
│   │   ├── images.go               # ExtractInlineImageURLs, FetchInlineImage, RewriteInlineImageTags; SkypeToken auth
│   │   ├── images_test.go          # tests for URL extraction, rewrite, fetch (httptest.Server)
│   │   ├── conversations.go        # ListAllConversations: chatsvc full-scan, backwardLink pagination, MRI extraction
│   │   ├── conversations_test.go   # tests for decode, pagination follow, maxPages guardrail
│   │   ├── eventnames.go           # EventName(): (type, subtype) → human-readable string; shared by activity and live
│   │   └── trouter/
│   │       ├── client.go           # Trouter WebSocket client: negotiate, Socket.IO handshake, reconnect loop
│   │       ├── events.go           # Event type; parseMessaging, parsePresence, emojiFor
│   │       ├── decode.go           # Socket.IO frame decoder
│   │       ├── frame.go            # WebSocket frame helpers
│   │       ├── endpoint.go         # Trouter endpoint negotiation
│   │       └── register.go         # route registration (activity, calendar, messaging)
│   ├── sharepoint/
│   │   ├── blob.go                 # FetchBlob: SharePoint file download; TenantHostFromURL
│   │   ├── blob_test.go            # tests for FetchBlob
│   │   ├── tokens.go               # SharePoint TokenManager: OAuth2 refresh-token grant targeting <tenant>.sharepoint.com/.default
│   │   └── tokens_test.go          # tests for token acquisition error paths
│   └── output/
│       └── presenter.go            # Layer 2: overflow truncation, footer, stderr attachment; --json bypass
├── ARCHITECTURE.md                 # two-layer rationale + ref grammar + entity model
├── README.md                       # quick start, command table
├── CLAUDE.md                       # agent-facing skill summary
├── CODING-INSTRUCTIONS.md          # copied from _cli-template
├── docs/
│   ├── auth.md
│   ├── read.md
│   ├── history.md
│   ├── search.md
│   ├── activity.md
│   ├── calendar.md
│   ├── meetings.md
│   ├── send.md
│   ├── chats.md
│   ├── channels.md
│   ├── teams.md
│   ├── people.md
│   ├── me.md
│   ├── id.md
│   ├── mail.md
│   ├── open.md
│   ├── daemon.md
│   └── live.md                     # live streaming command (Trouter WebSocket)
└── .claude/skills/
    └── update-docs/
        └── SKILL.md                # /update-docs skill
```

### Entry Point Contract

```go
func main() {
    if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
        slog.Error("fatal", "err", err)
        os.Exit(1)
    }
}

func run(args []string, stdout, stderr io.Writer) error { … }
```

`run` takes explicit I/O writers. Tests pass `bytes.Buffer`; production passes `os.Stdout`/`os.Stderr`. No I/O is hardcoded below `main()`.

### Layer 1 → Layer 2 Bridge

`cmd/` functions return `(string, error)` — raw output string and execution error. `main.go`'s `WrapWithPresenter` captures the output, measures elapsed time, and calls `output.Format` before writing to `stdout`. When `--json` is set on the command, `WrapWithPresenter` bypasses `output.Format` entirely and writes the buffer verbatim — no footer, no overflow.

---

## Design Constraints

**Layer 1 must be raw and lossless.** Do not truncate, annotate, or transform output inside execution code. Pass it up.

**Layer 2 must not call Graph.** Presentation logic has no business making API calls. If you find yourself needing to fetch additional data in the presenter, it belongs in a Layer 1 command.

**Output must be pipeable.** Every command's stdout must survive `| grep`, `| jq`, `| head`. The metadata footer uses bracket syntax (`[exit:0]`) that is unlikely to appear as data content and can be stripped with `grep -v '^\[exit:'` if needed.

**Commands are not interactive.** No `readline`, no spinners on stdout, no "press enter to continue." The caller is an LLM running in a loop.

---

## JSON Output Mode (`--json`)

Selected commands expose a `--json` flag that switches output from human-readable plain text to **NDJSON** (newline-delimited JSON). The default plain-text output is the primary format for LLM agents; `--json` is for programmatic consumers.

### Rules

**Layer 2 is bypassed entirely.** When `--json` is set, `WrapWithPresenter` writes the raw NDJSON buffer directly to stdout and returns without emitting the `[exit:N | Xms]` footer, overflow notices, or stderr attachment. The footer would corrupt the NDJSON stream.

**One JSON object per line.** No top-level array, no envelope. Each logical record is a single compact JSON object followed by a newline — the NDJSON convention. `wc -l` counts records; `grep` filters them; `jq -c '.'` validates them.

**Errors go to stderr only, exit non-zero.** In JSON mode, error messages are written to stderr as plain text. stdout may be empty or contain partial NDJSON if an error occurs mid-stream. No JSON error object is written to stdout — the stream must remain parseable.

**Pagination trailers.** Commands that page results emit a trailer object as the final line when more results exist:

```
{"_pagination": {"has_more": true, "next_cursor": "dXNlcjpVMDYx"}}
```

Pass `--cursor <next_cursor>` to fetch the next page. No trailer is emitted on the last page. The leading underscore makes `_pagination` unambiguously not a data record.

**No auto-pagination.** Callers must page explicitly. There is no `--all` flag.

**Output stability is a contract.** Within a version series, `--json` field names and types are stable. Adding new fields is allowed (callers must tolerate unknown keys). Removing or renaming fields, or changing a field's type, is a breaking change.

### Per-Command Schemas

Full field documentation is in each command's doc file under `docs/`. Quick reference:

| Command | Record fields | Trailer |
|---|---|---|
| `teams list --json` | `id`, `short_id`, `displayName`, `description` | none |
| `channels list --json` | `id`, `short_id`, `displayName`, `membershipType`, `teamId` | none |
| `chats list --json` | `id`, `short_id`, `chatType`, `topic`, `displayName`, `lastUpdatedDateTime`, `participants` | `_pagination` when more exist |
| `people --json` | `id`, `short_id`, `displayName`, `userPrincipalName`, `mail`, `jobTitle`, `department` | none |
| `history --json` | `id`, `type`, `from`, `createdDateTime`, `body`, `attachments?`, `reactions?`, `replyToId?`, `blobs?[]` | `_pagination` when more exist |
| `read user: --json` | `id`, `short_id`, `displayName`, `userPrincipalName`, `mail`, `jobTitle`; Plane A additions when available: `department?`, `officeLocation?`, `companyName?`, `givenName?`, `surname?`, `mri?`, `manager_chain?[]`, `direct_reports?[]` — see `docs/read.md` | none |
| `read <message-ref> --json` | `id`, `type`, `from`, `createdDateTime`, `body`, `attachments?`, `reactions?`, `replyToId?`, `blobs?[]` | none (NDJSON: root first, then replies) |
| `read blob: --json` | `id` (`blob:<8hex>`), `source`, `url`, `name`, `path`, `bytes` | none |
| `search --users --json` | `id`, `short_id`, `displayName`, `userPrincipalName`, `mail`, `jobTitle`, `department` | none |
| `search --teams --json` | `id`, `short_id`, `displayName` | none |
| `search --channels --json` | `channelId`, `short_id`, `displayName`, `teamId`, `ref` | none |
| `search --chats --json` | `id`, `short_id`, `displayName`, `chatType`, `ref`; or `{"_meta":{"matched":0,"scanned":N,"source":"planea"\|"graph"}}` when nothing found | `{"_meta":{"matched":M,"shown":N,"scanned":S,"source":"planea"}}` when more than `--limit` match; no-results trailer replaces records |
| `activity --json` | `type`, `chatId`, `chat_short_id`, `from?`, `createdDateTime`, `preview?`, `chatRef`, `recordingName?`, `recordingUrl?`, `recordingDuration?` | always emits `_pagination` |
| `calendar list --json` | `id`, `short_id`, `subject`, `start`, `end`, `isAllDay`, `isOnlineMeeting`, `isCancelled`, `organizer`, `joinUrl`, `responseStatus` | none |
| `meetings list --json` | `id`, `short_id`, `subject`, `start`, `end`, `organizer`, `joinUrl` | none |
| `meetings transcript --json` | `topic`, `source`, `meetingId`, `transcriptId`, `createdDateTime`, `recordingUrl`, `meetingEnd`, `transcript` (or `vtt` with `--vtt`); `path` when `--out` is used | none |
| `meetings transcripts --json` | `meetingId`, `id`, `createdDateTime`, `ref` | none |
| `meetings acquire-transcripts --json` | `status`, `meetingId`, `transcriptId`, `subject`, `createdDateTime`, `vttFile`, `txtFile`, `reason` | none |
| `meetings recordings --json` | `url`, `displayName`, `duration`, `createdAt` | none |
| `id --json` | `short_id`, `kind`, `native_id`, `display`, `upn`, `last_seen` | none |
| `mail list --json` | `id`, `short_id`, `conversationId`, `conversation_short_id`, `subject`, `from`, `receivedDateTime`, `isRead`, `hasAttachments`, `bodyPreview`, `threadCount` | `_pagination` when more exist |
| `mail folders --json` | `id`, `short_id`, `ref`, `displayName`, `totalItemCount`, `unreadItemCount`, `childFolderCount`; `depth` (omitted in default/`--parent` mode; present in `--recursive` mode) | none |

---

## Reference

- `CODING-INSTRUCTIONS.md` — Go style, error handling, testing rules
