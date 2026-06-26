# id

Resolve any teamscli identifier in both directions: short ID ↔ native Graph ID.

## Usage

```
teamscli id <id> [--json] [--profile <name>]
```

`<id>` is a single positional argument. Accepted forms:

| Form | Example |
|---|---|
| Bare short ID (8 hex chars) | `e10a8b3d` |
| Kinded short ID | `team:e10a8b3d`, `channel:6b88f345`, `chat:ec6c3175`, `user:c94894b7`, `meeting:3e34840a`, `blob:a3f2b1c8` |
| Native Graph ID (GUID) | `3190489e-8850-4088-b039-297f1ca3be51` |
| Kinded native ID | `meeting:AAMkAGM2Y2M2...` |

`event:` is accepted as an alias for `meeting:` kind.

## Flags

| Flag | Default | Description |
|---|---|---|
| `--json` | false | Emit a single JSON object instead of plain text |
| `--profile <name>` | *(default profile)* | Credential profile to use |

## Output format

### Plain text

```
kind:       team
short_id:   team:e10a8b3d
native_id:  3190489e-8850-4088-b039-297f1ca3be51
display:    Contoso Engineering
last_seen:  2026-05-21T14:32:10Z

[exit:0 | 1ms]
```

For `user` entries, a `upn` field is printed instead of (or in addition to) the display line:

```
kind:       user
short_id:   user:c94894b7
native_id:  3f2504e0-4f89-11d3-9a0c-0305e82c3301
display:    Ada Lovelace
upn:        ada.lovelace@example.com
last_seen:  2026-05-21T14:32:10Z
```

For `channel` entries, a `team_id` field is printed (the native team GUID the channel belongs to):

```
kind:       channel
short_id:   channel:6b88f345
native_id:  19:abc123def456@thread.tacv2
display:    General
team_id:    3190489e-8850-4088-b039-297f1ca3be51
last_seen:  2026-05-21T14:32:10Z
```

### Error when not cached

If the ID is not in the local cache, the command exits 1:

```
[stderr] id not found in cache: e10a8b3d
[stderr] hint: run a list command first, e.g. teamscli teams list
[exit:1 | 1ms]
```

## JSON schema

Emits a single JSON object (not NDJSON — only one record is ever returned):

| Field | Type | Notes |
|---|---|---|
| `short_id` | string | Kinded short ID, e.g. `team:e10a8b3d` |
| `kind` | string | One of: `user`, `team`, `channel`, `chat`, `meeting`, `blob` |
| `native_id` | string | Full native Graph ID |
| `display` | string | Display name as last seen |
| `upn` | string | UPN/email; non-empty for `user` and `channel` (team owner UPN); empty otherwise |
| `last_seen` | string | ISO 8601 timestamp of when the cache entry was last written |

```json
{"short_id":"team:e10a8b3d","kind":"team","native_id":"3190489e-8850-4088-b039-297f1ca3be51","display":"Contoso Engineering","upn":"","last_seen":"2026-05-21T14:32:10Z"}
```

## Examples

```sh
# Resolve a bare short ID to its native Graph ID
teamscli id e10a8b3d

# Same result — resolve native ID to its short ID
teamscli id 3190489e-8850-4088-b039-297f1ca3be51

# Kinded short ID
teamscli id team:e10a8b3d

# Look up a meeting by short ID
teamscli id meeting:3e34840a

# Machine-readable lookup
teamscli id e10a8b3d --json | jq .native_id

# Resolve a short channel ID to the team it belongs to
teamscli id channel:6b88f345 --json | jq .upn
```

## Cache

The ID cache is a SQLite database at:

```
~/.config/teamscli/<profile>/ids.db
```

It is populated lazily — every `list` and `show` command writes the entities it returns into the cache as a side effect. There is no separate sync command. If `teamscli id` returns "not found", run the relevant list command first:

| Kind | Command to populate |
|---|---|
| `team` | `teamscli teams list` |
| `channel` | `teamscli channels list --team <id>` |
| `chat` | `teamscli chats list` |
| `user` | `teamscli people <query>` or `teamscli search --users <query>` |
| `meeting` / `event` | `teamscli calendar list` or `teamscli meetings list` |
| `blob` | `teamscli read <message-ref>` or `teamscli history <ref>` (populated as a side-effect when a message with inline images or SharePoint attachments is read) |
### Cursor cache

The same `ids.db` file also contains a `cursor_cache` table that stores short pagination cursors (`cursor:XXXXXXXX`). Cursors expire after 24 hours and are pruned opportunistically on each write. The `id` command does not resolve cursor tokens — they are internal to pagination and are not displayed.
Short IDs are deterministic: `sha256(nativeID)[:4]` encoded as 8 lowercase hex characters. The same native ID always produces the same short ID regardless of when or on which machine it was cached.

## Implementation

- `cmd/id.go` — command definition and plain-text/JSON formatting
- `internal/idcache/idcache.go` — SQLite cache: open, write, lookup by short ID or native ID
- `cmd/helpers.go` — `cacheFor` (opens the profile-scoped DB) and `shortRef` (formats a kinded short ID string)
