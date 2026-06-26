# channels

List channels within a Microsoft Teams team.

## Usage

```
teamscli channels list --team <teamId> [--json] [--orig-id] [--profile <p>]
```

`--team` is required. Obtain team IDs from `teamscli teams list`. Accepts a short team ID (`team:e10a8b3d`) or a native GUID.

## Flags

| Flag | Default | Description |
|---|---|---|
| `--team <teamId>` | *(required)* | Team ID to list channels for; accepts short ID (`team:e10a8b3d`) or native GUID |
| `--json` | false | Emit NDJSON output instead of plain text |
| `--orig-id` | false | Use native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

## Output format

One channel per block. Non-standard channels include a membership-type badge:

```
General  (channel:6b88f345)
    → teamscli history channel:6b88f345

Private Notes  (channel:5517cd71)  [private]
    → teamscli history channel:5517cd71
```

The `[<membershipType>]` badge is omitted for `standard` channels; it is shown for `private`, `shared`, and any other non-standard values returned by Graph.

## JSON schema

One object per channel (NDJSON):

| Field | Type | Notes |
|---|---|---|
| `id` | string | Channel ID (native `19:…@thread.tacv2`) |
| `short_id` | string | Short ID for this channel, e.g. `channel:6b88f345` |
| `displayName` | string | Channel display name |
| `membershipType` | string | `standard`, `private`, or `shared`; empty string when not returned |
| `teamId` | string | Parent team ID (injected by CLI, not from Graph response) |

```json
{"id":"19:abc123...@thread.tacv2","short_id":"channel:6b88f345","displayName":"General","membershipType":"standard","teamId":"3190489e-8850-4088-b039-297f1ca3be51"}
```

## Drill-down hints

Each channel row emits:

```
→ teamscli history channel:<shortId>
```

By default, short IDs are used in drill-down hints (e.g. `channel:6b88f345`). Pass `--orig-id` to emit native IDs instead. The legacy `team:<T>/channel:<C>` form is still accepted as input but is no longer emitted.

`channel:<shortId>` refs work directly with `history`, `read`, and `search --in` — the team ID is resolved automatically from the ID cache.

## Implementation

Calls `GET /teams/<teamId>/channels`. Returns all channels in a single response; no pagination. The `teamId` field in JSON output is injected client-side because the Graph response does not include it.
