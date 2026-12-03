# teamscli

**Microsoft Teams and Outlook from the command line.**

One binary. Works with your existing corporate account — no IT ticket, no service principal, no configuration beyond logging in. Works interactively, in shell scripts, and as a tool for LLM agents.

---

## What it does

```sh
$ teamscli calendar today
09:30 - 10:00  Daily standup  [Online] [accepted]
    organizer: Smith, Alice <alice.smith@example.com>
    → teamscli read event:3e34840a

14:00 - 15:00  Architecture review  [Online] [organizer]
    organizer: Doe, Jane <jane.doe@example.com>
    → teamscli read event:715e309e

[exit:0 | 312ms]
```

```sh
$ teamscli activity --since 1d
[1] Jones, Bob reacted 👍 · 2026-06-20 09:14
    on: Build is green ✓
    → teamscli read chat:7b3a1d92:1779894571878

[2] Chen, Carol mentioned you · 2026-06-20 08:51
    Hey, can you review the PR?
    → teamscli read channel:5517cd71:1700000000000

[exit:0 | 580ms]
```

```sh
$ teamscli search "deployment blocked" --limit 3
[chat] Smith, Alice (alice.smith@example.com)  2026-06-19 16:43
  deployment blocked on the staging cluster since this morning
  → teamscli read chat:979ab989:1777969806674

[channel] Jones, Bob (bob.jones@example.com)  2026-06-19 14:12
  PR merged but deployment blocked — checking rollback
  → teamscli read channel:1bffa9b5:1741600201494

— 2 of 143 results shown. For next page:
  teamscli search "deployment blocked" --cursor 2
[exit:0 | 1.2s]
```

Every result carries a `→ teamscli read <ref>` drill-down hint — no need to construct IDs by hand.

---

## Why not just use the Graph API directly?

Three problems teamscli solves that a raw API call doesn't:

**Works with what you already have.** Uses delegated auth with your own corporate credentials — the same access rights you have in the Teams client, nothing more, nothing less. No additional permissions required.

**Consistent, script-friendly output.** Plain text with a stable structure by default; `--json` switches to NDJSON (one object per line) for scripting and agent consumption. Responses over ~200 lines are automatically truncated with a `grep`/`tail` hint — large chat histories stay manageable. Every response ends with `[exit:0 | Xms]`.

**Full Teams coverage via Plane A.** Channel history, full-text search across all chats and channels, and real-time streaming are not available in the public Graph API. teamscli speaks the same internal protocol the Teams web client uses, acquired silently during login. Meeting transcripts use the Graph transcript API when the tenant consents to `OnlineMeetingTranscript.Read.All`, and fall back to a SharePoint/browser path otherwise.

---

## Install

**Brew:**
```
brew tap cgrossde/tap
brew trust cgrossde/tap
brew install teamscli
```

**From source:**
Requires Go 1.23+ and macOS (Keychain storage).

```sh
go install github.com/cgrossde/teamscli@latest
```

---

## First run

```sh
teamscli setup
```

Opens a Chrome window for corporate SSO. After auth completes, Chrome closes automatically. Optionally installs the Claude skill (`~/.claude/skills/teamscli/`) so an LLM agent can use teamscli without reading any docs.

All subsequent commands refresh the access token silently from the stored refresh token (~90-day lifetime). No browser needed again.

---

## Commands

### Identity & people

```sh
teamscli me                                    # who am I: UPN, MRI, tenant
teamscli people "Smith, Jane"                 # find a colleague by name or email
teamscli search --users alice                 # broader directory search

# Full org-chart profile: title, department, office, manager chain (Board → L1 → L2…),
# and direct reports — all from one command
teamscli read user:alice.smith@example.com
teamscli read user:alice.smith@example.com --json | jq '.manager_chain[].displayName'
teamscli read user:alice.smith@example.com --json | jq '[.direct_reports[].userPrincipalName]'
```

### Calendar & meetings

```sh
teamscli calendar today                  # today's events with join URLs
teamscli calendar next --show-body       # next upcoming event + body
teamscli calendar list --since monday    # events since Monday
teamscli meetings list                   # Teams meetings only, next 7 days
teamscli meetings transcript event:AAMkADI2YWY...   # Graph transcript (or browser fallback)
teamscli meetings transcripts event:AAMkADI2YWY...  # list available transcripts
teamscli meetings acquire-transcripts --since 7d --out ~/meeting-transcripts  # bulk download
```

### Chats & channels

```sh
teamscli chats list                      # recent DMs, group chats, meeting chats
teamscli history chat:ec6c3175           # last 20 messages in a chat
teamscli history chat:ec6c3175 --since 7d --type message   # only user messages, past week
teamscli history channel:5517cd71        # channel history (no admin consent needed)
teamscli read chat:ec6c3175:1716284400000    # one specific message
```

### Search

```sh
teamscli search "sprint planning"            # full-text across all chats + channels
teamscli search "from:alice@example.com deploy"  # KQL: filter by sender
teamscli search "release" --in chat:ec6c3175     # scoped to one chat
teamscli search --users alice                # directory user search
teamscli search --chats "platform team"     # find a chat by participant or topic
```

### Activity feed

```sh
teamscli activity                        # incremental: only what's new since last run
teamscli activity --since 7d --full      # re-scan past week, reset cursor
teamscli activity --type mention         # @mentions only
teamscli activity --type reaction        # emoji reactions on your messages
```

### Mail

```sh
teamscli mail list                       # recent inbox, deduplicated by thread
teamscli mail show mail:a1b2c3d4         # one message, HTML→Markdown
teamscli mail thread thread:7f8e9a0b     # full conversation, quote-stripped
teamscli mail search "budget approval"   # search the mailbox
```

### Write

teamscli supports two write operations: sending a new message to a chat and replying to a chat or channel message.

```sh
teamscli send "Build passed ✓" --to chat:ec6c3175
echo "$(cat report.md)" | teamscli send --to chat:ec6c3175
teamscli reply "Done" --to channel:5517cd71:1746100000000
```

**Both commands enforce a hard allowlist before any API call is made.** The allowlist is empty by default and must be populated by hand:

```go
// internal/graph/whitelist.go
var AllowedWriteChats = map[string]bool{
    "19:abc123...@thread.v2": true,
}
```

Attempting to send to an unlisted target exits immediately with an error — no token is loaded, no network call is made.

**Why the allowlist exists.** Two reasons, both deliberate:

First, we believe that replies and messages to colleagues should come from a human. An agent that silently posts into a shared channel or a 1:1 DM on your behalf — even with good intentions — erodes the trust that makes those conversations work. The allowlist forces a conscious decision: you choose which conversations an agent is permitted to write into.

Second, it prevents a runaway agent from causing damage at scale. Without a hard gate, a misbehaving or prompt-injected agent could spam channels, impersonate you in DMs, or flood a thread before anyone notices. The allowlist is the simplest possible circuit breaker: if the target isn't on the list, nothing happens.

The intended pattern is a dedicated **bot chat** or a **test channel** added to the allowlist — a contained surface where automated output is expected and accepted by everyone in it.

### Real-time

```sh
teamscli live --json                         # stream all events as NDJSON
teamscli live --type mention --type reaction # only mentions and reactions
teamscli live --in chat:ec6c3175 --json      # scope to one conversation
```

### Utility

```sh
teamscli presence get                    # your current presence + OOF status
teamscli presence set dnd                # set Do Not Disturb
teamscli open chat:ec6c3175             # open in the Teams desktop app
teamscli id team:e10a8b3d               # resolve short ID ↔ native Graph ID
```

---

## Output contract

Output is designed to be consistent whether you're reading it in a terminal, piping it through `jq`, or feeding it to an agent:

- **Every response ends with `[exit:0 | Xms]`** — success, failure, and duration on every call.
- **Overflow at ~200 lines** — large outputs are truncated; full content written to `/tmp/teamscli-output-N.txt` with `grep`/`tail` hints appended.
- **Drill-down hints on every row** — `→ teamscli read <ref>` lines let you navigate without constructing IDs by hand.
- **Paginated commands emit a ready-to-run next-page command** — all active flags are reconstructed in the footer.
- **`--json` mode** — NDJSON output (one object per line), no footer, pagination via `{"_pagination": {"next_cursor": "..."}}` trailer. Pipe into `jq` or feed the next command directly.

---

## Multi-profile support

```sh
teamscli auth login --profile personal   # second account
teamscli auth default --profile work     # set default
teamscli calendar today --profile personal
```

Each profile is a separate Keychain entry. `--profile` is optional on every command; the configured default is used when omitted.

---

## Docs

- [`docs/auth.md`](docs/auth.md) — PKCE flow, Plane A token, daemon, multi-profile
- [`docs/read.md`](docs/read.md) — `<ref>` syntax, message schema, blob/SharePoint download
- [`docs/history.md`](docs/history.md) — pagination, date filters, message types
- [`docs/search.md`](docs/search.md) — full-text (KQL), directory modes, `--in`, `--surface`
- [`docs/activity.md`](docs/activity.md) — notifications feed, incremental cursor, type taxonomy
- [`docs/calendar.md`](docs/calendar.md) — calendarView, event schema, drill-down hints
- [`docs/meetings.md`](docs/meetings.md) — Graph/browser transcript fetch, bulk acquisition, recordings
- [`docs/mail.md`](docs/mail.md) — list/show/thread/search, quote-stripping, attachments
- [`docs/send.md`](docs/send.md) — send/reply, write allowlist, body resolution
- [`docs/live.md`](docs/live.md) — Trouter WebSocket, event types, reconnection
- [`docs/presence.md`](docs/presence.md) — get/set presence, forcedAvailability
- [`docs/open.md`](docs/open.md) — deep links into Teams and Outlook desktop apps
- [`ARCHITECTURE.md`](ARCHITECTURE.md) — two-layer design, entity model, `<ref>` grammar

