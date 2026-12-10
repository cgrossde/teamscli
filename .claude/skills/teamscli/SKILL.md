---
name: teamscli
description: >
  Read Microsoft Teams chats, calendar, meetings, and meeting transcripts.
  Browse Outlook mail (inbox, sent, threads). Look up colleagues.
  Use whenever the user wants to read Teams messages, check the calendar,
  fetch a meeting transcript, browse email, or look up a colleague.
argument-hint: "<command> [args]"
allowed-tools:
  - Bash
---

# teamscli

You have `teamscli` on PATH. **The CLI is self-documenting — run `teamscli --help` or `teamscli <command> --help` whenever you are unsure of flags or syntax.** Plain-text output includes `→ teamscli <cmd> <ref>` drill-down hints on every row; follow them rather than constructing IDs yourself.

Every command appends `[exit:N | Xms]`. Output > 200 lines is truncated; full content in `/tmp/teamscli-output/output-N.txt`.

## High-value workflows

### Auth
```sh
teamscli auth status                  # check token expiry and Plane-A status
teamscli auth reauth                  # re-authenticate (opens browser)
teamscli auth daemon start            # install launchd auto-refresh every 45 min
```

### Today / next event
```sh
teamscli calendar today               # all events today with time, organizer, RSVP
teamscli calendar today --no-cancelled
teamscli calendar next                # the single next upcoming event (full detail)
teamscli calendar show event:715e309e --show-body  # attendees + body + join URL
```

### Chat history
```sh
teamscli chats list --since 7d               # recent chats sorted by activity
teamscli chats list --type meeting --since 7d
teamscli history chat:46fe4bf4               # newest-first messages in a chat
teamscli history chat:46fe4bf4 --since 2d    # narrow by date
teamscli history channel:5517cd71            # channel messages (Plane A, no admin consent)
```

### Read a specific resource
```sh
teamscli read chat:46fe4bf4:1779460282710    # one message
teamscli read event:715e309e --show-body     # full calendar event
teamscli read user:alice.example@contoso.com   # profile + manager chain + direct reports
teamscli read mail:a1b2c3d4                  # one email as Markdown
teamscli read thread:7f8e9a0b               # full email conversation
```

### Find people and conversations
```sh
teamscli people "Alice Smith"                # primary directory lookup
teamscli search --users "Alice Smith"         # identical lookup/output
teamscli search --chats "onboarding"         # find a chat by name (full Plane A scan)
teamscli search --teams "platform"           # find a team by display name
```

### Full-text search (Plane A required)
```sh
teamscli search "sprint planning"
teamscli search "from:alice.smith@contoso.com budget"
teamscli search "deploy" --surface channel   # channels only
teamscli search "trip agent" --in chat:46fe4bf4   # scoped to one chat
```

### Mail
```sh
teamscli mail list --since 3d               # inbox
teamscli mail list --unread
teamscli mail sent --since 3d               # sent items
teamscli mail show mail:a1b2c3d4            # one message as Markdown
teamscli mail thread thread:7f8e9a0b        # full conversation, quote-stripped
teamscli mail search "release approval" --from alice.smith@contoso.com
teamscli mail move mail:a1b2c3d4 --to archive       # move to Archive (new ref returned)
teamscli mail move mail:a1b2c3d4 --to deleted        # move to Deleted Items
teamscli mail folders                                # list top-level folders with subfolder counts
teamscli mail folders --parent folder:ec6c3175       # list children of a folder
teamscli mail folders --recursive                    # full tree with ASCII connectors
teamscli mail folders --recursive --json | jq '.depth,.displayName'  # walk tree as NDJSON
```

### Meeting transcripts
```sh
# Preferred: event ref from meetings list / calendar show
teamscli meetings transcript event:AAMkADI2YWYwYWYwLWFm...
teamscli meetings transcripts event:AAMkADI2YWYwYWYwLWFm...   # list available transcripts
teamscli meetings transcript transcript:<meeting-id>:<transcript-id> --json | jq .transcript

# Bulk acquisition for a date range
teamscli meetings acquire-transcripts --since 2026-11-01 --before 2026-11-07 --out ~/meeting-transcripts

# Fallback when transcript scopes are not granted (chat ref)
teamscli chats list --type meeting --since 7d
teamscli meetings transcript chat:46fe4bf4

# List recordings without fetching transcript
teamscli meetings recordings chat:46fe4bf4
```

`--source auto` (default) uses Graph when the token has
`OnlineMeetings.Read` + `OnlineMeetingTranscript.Read.All`, otherwise the
browser path for event/join-URL/chat refs. A `note:` line (JSON: `note`) reports the fallback.
On the browser path, `event:` refs and `--date` only accept a recording of that
occurrence; otherwise the command fails instead of returning an older recording.
`transcript:` refs require Graph scopes; there is no browser equivalent.
Use `--source graph` to force Graph or `--source browser` to force Chrome.

### Activity
```sh
teamscli activity                            # Teams bell-icon feed (incremental)
teamscli activity --since 7d                 # re-scan past week (resets the cursor)
teamscli activity --type mention             # @mentions only
teamscli activity --type calendar            # meeting invite notifications
```

**`activity` is the Teams bell-icon feed** — reactions, @mentions, missed calls, calendar invites. It is **not** a personal DM or group chat notification feed. For those, use `chats list` + `history`.

### Download files
```sh
teamscli read blob:7c1e9d22                  # cached attachment from a previous message read
teamscli read 'https://contoso-my.sharepoint.com/:p:/p/...'   # SharePoint/OneDrive URL (DLP-tolerant)
teamscli read blob:7c1e9d22 --out ~/Downloads/
```

### Identity and open
```sh
teamscli me                                  # your UPN, display name, MRI
teamscli open chat:46fe4bf4                  # open in Teams desktop (macOS)
teamscli open event:715e309e --url           # print Teams deeplink without launching app
teamscli id a3f2b1c8                         # resolve short ↔ native ID
```

---

## Rules that `--help` won't tell you

**Follow the `→` hints.** Every list command emits `→ teamscli read <ref>` or `→ teamscli history <ref>` lines. Use them directly — they are always the correct next command and carry the right short ID.

**Plane A renewal is normally automatic.** The daemon replaces the fixed
24-hour Plane A session after 12 hours; commands also attempt headless renewal
when a stored token is rejected. If `auth status` says `needs interactive
login`, run `teamscli auth reauth`. Full-text `search`, `activity`, `live`,
`search --chats`, and channel `history` require Plane A; user lookup degrades to
Graph-only.

**`search --chats` does a full conversation scan.** It walks every chat and meeting chat you're in (several seconds via Plane A, or falls back to 20 chats from Graph with a warning) and lists matches most recent first, up to `--limit` (default 25). Without Plane A the coverage is severely limited — run `auth reauth` first.

**Failures exit non-zero.** Check `$?` (or the `[exit:N]` footer); `--json` errors go to stderr with exit 1.

**Meeting chat date filters fall back silently.** Graph rejects `$filter` on meeting-type chat IDs. `history` detects this and drains pages client-side; no `--cursor` is available after that drain. Use a narrow `--since` window on high-volume meeting chats.

**The browser transcript path spawns Chrome.** With `--source auto`, Graph is used when transcript scopes are present; otherwise `meetings transcript` opens headless Chrome to authenticate with SharePoint. First browser call ~30–50 s; subsequent calls use cache (~70 ms). It will time out if the meeting was not recorded — don't call it speculatively. `--source graph` never spawns Chrome.

**`send` and `reply` are allowlist-gated.** The write-allow list in the binary is empty by default. Both commands fail immediately until a chat ID is added to `internal/graph/whitelist.go` and the binary is rebuilt.

**Truncated output.** Responses over ~200 lines are written to `/tmp/teamscli-output/output-N.txt` with a hint at the end. Use `head`/`grep`/`tail` on that file rather than re-running.

**`--json` suppresses the footer.** In JSON mode output is NDJSON (one object per line); the `[exit:N | Xms]` footer and overflow file are both suppressed. Errors go to stderr only. Paginated commands emit a `{"_pagination": {"next_cursor": "cursor:XXXXXXXX"}}` trailer as the last line.

There is more — live streaming, id lookup, `auth daemon`. **Run `teamscli --help` and `teamscli <command> --help` to discover them.**
