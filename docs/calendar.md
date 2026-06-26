# calendar

Browse your Outlook calendar. Subcommands: `list`, `show`, `today`, `next`.

## Usage

```
teamscli calendar list  [--since <date>] [--before <date>] [--limit N] [--json] [--profile <p>]
teamscli calendar show  <eventId> [--show-body]                                    [--profile <p>]
teamscli calendar today [--no-cancelled] [--json]              [--profile <p>]
teamscli calendar next  [--show-body] [--json]                 [--profile <p>]
```

## Flags

### `calendar list`

| Flag | Default | Description |
|---|---|---|
| `--since <date>` | today midnight | Start of query window |
| `--before <date>` | since + 7 days | End of query window |
| `--limit N` | 50 | Maximum number of events to return (0 = use default) |
| `--json` | false | Emit NDJSON output |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

### `calendar show`

| Flag | Default | Description |
|---|---|---|
| `--show-body` | false | Include the event body/description |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

### `calendar today`

| Flag | Default | Description |
|---|---|---|
| `--no-cancelled` | false | Hide cancelled events from output |
| `--json` | false | Emit NDJSON output |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

### `calendar next`

| Flag | Default | Description |
|---|---|---|
| `--show-body` | false | Include the event body/description |
| `--json` | false | Emit NDJSON (single event object, or empty stream if none upcoming) |
| `--orig-id` | false | Use full native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

`--since` / `--before` accept: `YYYY-MM-DD`, `today`, `yesterday`, `tomorrow`, weekday names (`monday` … `sunday`), or relative offsets `Nd` / `Nw` / `Nm` / `Ny` (e.g. `7d`, `2w`).

## Output format

### `list` / `today`

One event per two-line block:

```
09:00 - 10:00  Weekly Engineering Sync  [Online] [organizer]
    organizer: Ada Lovelace <ada.lovelace@example.com>
    → teamscli read event:3e34840a

14:00 - 14:30  1:1 with Manager  [Online] [accepted]
    organizer: Bob Martin <bob.martin@example.com>
    → teamscli read event:715e309e
```

`[Online]` suffix is appended when `isOnlineMeeting` is true. `[Cancelled]` is appended when `isCancelled` is true. The response status label (`accepted`, `organizer`, `tentative`, `declined`, `none`) is always shown.

### `next`

Full event detail (same as `show`):

```
subject:   Weekly Engineering Sync
time:      2026-05-21 09:00 – 10:00 CEST
organizer: Ada Lovelace <ada.lovelace@example.com>
attendees:
  Ada Lovelace <ada.lovelace@example.com>  [organizer]
  Bob Martin <bob.martin@example.com>  [accepted]
  Carol Chen <carol.chen@example.com>  [none]
location:  Teams Meeting
body:
  Agenda: sprint review and planning.
join:      https://teams.microsoft.com/l/meetup-join/...
```

Prints `no upcoming events in the next 7 days` when the calendar is clear.

In `--json` mode a single object is emitted for the next upcoming event, or nothing (empty NDJSON stream) when the calendar is clear.

### `show`

Same full-detail format as `next`. Accepts `meeting:<8hex>` (short ID), `event:<eventId>`, or a bare `AAMk…` native ID as the argument.

## JSON schema

`calendar list`, `calendar today`, and `calendar next` emit one object per event (NDJSON):

| Field | Type | Notes |
|---|---|---|
| `id` | string | Opaque native event ID |
| `short_id` | string | Short ID for this event, e.g. `meeting:3e34840a` |
| `subject` | string | Event title |
| `start` | string | Start datetime string from Graph (`2006-01-02T15:04:05.0000000`), wall-clock in event's timezone |
| `end` | string | End datetime string (same format) |
| `isAllDay` | bool | True for all-day events |
| `isOnlineMeeting` | bool | True when a Teams/online join URL is attached |
| `isCancelled` | bool | True when the event has been cancelled |
| `organizer` | string | Organizer display name |
| `joinUrl` | string | Teams join URL; empty string when not an online meeting |
| `responseStatus` | string | User's RSVP status: `accepted`, `organizer`, `tentativelyAccepted`, `declined`, `notResponded`, or `none` |

```json
{"id":"AAMkAGM2Y2M2...","short_id":"meeting:3e34840a","subject":"Weekly Engineering Sync","start":"2026-05-21T09:00:00.0000000","end":"2026-05-21T10:00:00.0000000","isAllDay":false,"isOnlineMeeting":true,"isCancelled":false,"organizer":"Ada Lovelace","joinUrl":"https://teams.microsoft.com/l/meetup-join/...","responseStatus":"organizer"}
```

`calendar show` has no `--json` flag and always emits plain text.

## Drill-down hints

`calendar list`, `calendar today`, and `calendar next` (plain text) append a drill-down line for each event:

```
→ teamscli read event:<shortId>
```

Pass this ref to `teamscli read` or `teamscli calendar show` to fetch full event details including attendees, body, and join URL.

`calendar show` and `calendar next` additionally emit a transcript hint for online meetings where the chat thread can be extracted from the join URL:

```
join:      https://teams.microsoft.com/l/meetup-join/...
    → teamscli meetings transcript chat:46fe4bf4
```

## Relation to `meetings list`

`meetings list` is a filtered view of the same Graph calendar endpoint restricted to events where `isOnlineMeeting=true`. The JSON schema is identical. Use `meetings list` when you want only Teams/Skype/online meetings; use `calendar list` for the full calendar.

## Implementation

- `list` / `today` / `next`: `GET /me/calendarView?startDateTime=...&endDateTime=...&$top=N&$select=...`
- `show`: `GET /me/events/<id>`
- `today`: hard-coded window from `[today 00:00, tomorrow 00:00)` local time.
- `next`: window from `[now, now+7d)`, returns the first event with a start time strictly after now.
- Datetime strings from Graph are wall-clock times in the event's named timezone; `teamscli` parses them using `time.LoadLocation` and the named zone. All displayed times are in **local system time** (`.Local()` applied to start and end before formatting).
