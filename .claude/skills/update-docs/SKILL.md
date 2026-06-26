---
name: update-docs
description: Update the teamscli docs/ directory, CLAUDE.md, and ARCHITECTURE.md to match the current source code. Use when the user asks to update docs, sync documentation, or invokes /update-docs.
allowed-tools:
  - Bash
  - Read
  - Edit
  - Write
  - Search
---

# Update teamscli Docs

Keep all documentation in sync with the current source. The targets are:

| File | Covers |
|------|--------|
| `CLAUDE.md` | Layer boundary, testing rules, new-command checklist, presenter patterns, no-real-data rule |
| `ARCHITECTURE.md` | Two-layer model, entity model, `<ref>` grammar, ID cache, package structure, design constraints |
| `docs/auth.md` | `auth` subcommands: PKCE flow, token lifecycle, Keychain, Chrome profile |
| `docs/read.md` | `read` command: accepted ref forms, flags, output format, JSON schema |
| `docs/history.md` | `history` command: flags, pagination, output format, JSON schema |
| `docs/chats.md` | `chats list` command: flags, output format, JSON schema, pagination |
| `docs/channels.md` | `channels list` command: flags, output format, JSON schema |
| `docs/teams.md` | `teams list` command: flags, output format, JSON schema |
| `docs/search.md` | `search` command: mode flags, linear scan, output format, JSON schema |
| `docs/activity.md` | `activity` command: flags, activity types, output format, JSON schema |
| `docs/people.md` | `people` command: flags, output format, JSON schema |
| `docs/calendar.md` | `calendar` subcommands: flags, output format, JSON schema |
| `docs/meetings.md` | `meetings` subcommands: transcript flow, recording detection, flags, JSON schema |
| `docs/send.md` | `send` and `reply` commands: allowlist, flags, output format |
| `docs/me.md` | `me` command: flags, output format, JSON schema |
| `docs/id.md` | `id` command: bidirectional lookup, flags, output format |

---

## Privacy rule — MUST apply everywhere

All documentation — examples, output samples, JSON snippets, flag descriptions, rendered output blocks — MUST use generic fictional identifiers only. NEVER use real names, real email addresses, real UPNs, real chat/channel/message IDs, real MRIs, real UUIDs, real SharePoint tenant URLs, or any other identifier that could identify a specific person or organisation.

Use instead:

| Kind | Use instead |
|---|---|
| Company / tenant name | `Contoso`, `Contoso Engineering` |
| Email / UPN | `alice.smith@contoso.com`, `bob.jones@contoso.com` |
| SharePoint tenant | `contoso-my.sharepoint.com` |
| Display names | `Alice Smith`, `Bob Jones`, `Carol Chen` |
| Teams channel IDs | `19:abc123def456789012345678901234ab@thread.tacv2` |
| Chat IDs | `19:aaaabbbb-1111-2222-3333-cccc@unq.gbl.spaces` |
| UUIDs / GUIDs | `11112222-3333-4444-5555-666677778888` |
| MRIs | `8:orgid:00000000-0000-0000-0000-000000000001` |
| Short IDs | `chat:ec6c3175`, `user:c94894b7` (fabricated 8-hex) |
| GitHub URLs | `https://github.com/example-org/example-repo` |

This applies when **writing new content AND when editing existing content** — replace any real identifiers encountered with the fictional equivalents above.


## Step 1: Identify what changed

```bash
git diff HEAD~10..HEAD --name-only
```

Adjust depth if the branch is newer. Map changed source files to affected docs:

| Changed source | Docs to check |
|----------------|---------------|
| `cmd/auth.go`, `internal/graph/auth.go`, `internal/keychain/` | `docs/auth.md`, `CLAUDE.md` |
| `cmd/read.go`, `internal/graph/refs.go` | `docs/read.md`, `CLAUDE.md`, `ARCHITECTURE.md` |
| `cmd/history.go`, `internal/graph/chats.go`, `internal/graph/teams.go` | `docs/history.md`, `CLAUDE.md` |
| `cmd/chats.go`, `internal/graph/chats.go` | `docs/chats.md`, `CLAUDE.md` |
| `cmd/channels.go`, `internal/graph/teams.go` | `docs/channels.md`, `CLAUDE.md` |
| `cmd/teams.go`, `internal/graph/teams.go` | `docs/teams.md`, `CLAUDE.md` |
| `cmd/search.go` | `docs/search.md`, `CLAUDE.md` |
| `cmd/activity.go`, `internal/graph/activity.go` | `docs/activity.md`, `CLAUDE.md` |
| `cmd/people.go`, `internal/graph/people.go` | `docs/people.md`, `CLAUDE.md` |
| `cmd/calendar.go`, `internal/graph/calendar.go` | `docs/calendar.md`, `CLAUDE.md` |
| `cmd/meetings.go`, `internal/graph/meetings.go`, `internal/graph/transcript.go`, `internal/browser/` | `docs/meetings.md`, `CLAUDE.md` |
| `cmd/send.go`, `cmd/reply.go`, `internal/graph/whitelist.go` | `docs/send.md`, `CLAUDE.md` |
| `cmd/me.go` | `docs/me.md`, `CLAUDE.md` |
| `cmd/id.go`, `internal/idcache/` | `docs/id.md`, `ARCHITECTURE.md` |
| `internal/graph/messages.go`, `internal/graph/html.go` | `docs/read.md`, `docs/history.md` |
| `internal/graph/client.go` | `ARCHITECTURE.md` |
| `internal/output/presenter.go` | `ARCHITECTURE.md`, `CLAUDE.md` |
| `main.go` | `ARCHITECTURE.md`, `CLAUDE.md` |

Read only the source files relevant to the changed docs. Do not read unchanged packages.

---

## Step 2: For each stale doc, identify the gaps

Compare source to doc. Look for:

- **New commands or subcommands** not documented
- **New flags** not listed in the doc
- **Changed `<ref>` forms** — new kinds, new syntax variants
- **Changed output format** — new fields, new lines, renamed fields, new drill-down hints (`→ teamscli ...`)
- **New JSON fields** missing from the schema table
- **Removed or renamed flags/fields**
- **New behaviour** worth documenting (e.g. new activity types, new transcript path, recording detection changes)

Do **not** update without user approval:

- **`ARCHITECTURE.md`** structural changes — anything that modifies the two-layer model, entity model, design constraints, or rationale prose. Additive factual updates (new files in the package tree, new fields in the JSON schema table, new `<ref>` forms) are fine without asking.
- **`CLAUDE.md`** checklist and testing rules — additions are fine; removing or changing an existing entry requires approval.
- **`CODING-INSTRUCTIONS.md`** — any change, because every rule here affects all future code.

For these, **stop before editing** and present the proposed change:

```
Proposed change to ARCHITECTURE.md:
  Section "Package structure" — add internal/idcache/me_cache_test.go entry
  Reason: new test file added in recent commits

Approve? (yes / no / edit)
```

Apply only on explicit approval. If the user says no or edits, adjust and re-present.

Silently update (no approval needed):

- `docs/*.md` — always kept current without asking
- `CLAUDE.md` — adding a new command row or flag that didn't exist before
- `ARCHITECTURE.md` — additive factual edits: new file in package tree, new `<ref>` form, new field in JSON schema table

---

## Step 3: Update each stale doc

### `CLAUDE.md`

- **Testing rules and checklist**: reflect any new patterns or requirements.
- **Known quirks**: add any new Graph API gotchas discovered.

### `ARCHITECTURE.md`

- **Package structure** tree: add new files, remove deleted ones. Keep the tree aligned with what actually exists on disk.
- **Entity model**: update if new Graph entities were added or relationships changed.
- **`<ref>` syntax table**: add new forms; remove forms no longer emitted.
- **ID cache section**: update if cache kinds or DB schema changed (e.g. new table, new column).

### `docs/*.md`

**Flags section** — one bullet per flag, format:
```
- `--flag-name value`: Description. Default: `value` (omit if no default).
```

**Output format** — show a realistic rendered example. Use plausible-looking IDs and dates. See the privacy rule above for the full list of fictional placeholders to use.

**JSON schema table** — columns: `Field | Type | Notes`. Notes explain semantics, not Go types. Fields with `omitempty` in source: note "omitted when empty".

**`→ teamscli` drill-down hints** — document every hint emitted in the plain-text output. Agents rely on these to navigate without constructing IDs manually.

**Pagination** — if the command emits a `{"_pagination": ...}` NDJSON trailer, document the trailer fields and the `--cursor` usage pattern.

---

## Step 4: Verify

After editing, re-read each changed doc:

- No section references a flag or field that no longer exists in source
- JSON schema table columns match actual `json:"..."` struct tags in source
- Every `→ teamscli` hint emitted by the command is listed in the doc
- The `## Implementation` section (if present) names the correct files
- No real names, emails, company names, IDs, or URLs in any example (see privacy rule)

---

## Step 5: Report

Print a one-line summary per file touched:

```
CLAUDE.md               — updated: added --check-recordings flag to meetings list
ARCHITECTURE.md         — updated: package tree (internal/idcache/me_cache_test.go)
docs/meetings.md        — updated: --check-recordings flag, recording indicator output
docs/calendar.md        — updated: transcript drill-down hint in today/list output
docs/activity.md        — no changes needed
```

Do not commit. The user decides when to commit.
