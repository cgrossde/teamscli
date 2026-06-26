# teams

List Microsoft Teams teams the authenticated user has joined.

## Usage

```
teamscli teams list [--json] [--profile <p>]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--json` | false | Emit NDJSON output instead of plain text |
| `--orig-id` | false | Use native IDs in drill-down hints instead of short IDs |
| `--profile` | *(default profile)* | Credential profile to use |

## Output format

One team per block. Description is truncated to 60 characters:

```
Contoso Engineering  (3190489e-8850-4088-b039-297f1ca3be51)
Core infrastructure team.
    → teamscli channels list --team team:e10a8b3d

Customer Success  (8a21cf4b-cccc-4242-dddd-1a2b3c4d5e6f)
    → teamscli channels list --team team:d9f01a2c
```

Teams with no description emit only the name/ID line and the drill-down hint. The drill-down is printed for every team regardless of `--json` mode.

## JSON schema

One object per team (NDJSON):

| Field | Type | Notes |
|---|---|---|
| `id` | string | Team ID (native AAD group GUID) |
| `short_id` | string | Short ID for this team, e.g. `team:e10a8b3d` |
| `displayName` | string | Team display name |
| `description` | string | Team description; empty string when not set |

```json
{"id":"3190489e-8850-4088-b039-297f1ca3be51","short_id":"team:e10a8b3d","displayName":"Contoso Engineering","description":"Core infrastructure team."}
```

## Drill-down hints

Each team row emits:

```
→ teamscli channels list --team team:<shortId>
```

By default, short IDs are used in drill-down hints (e.g. `team:e10a8b3d`). Pass `--orig-id` to emit native GUIDs instead.

Use this to enumerate the channels in that team.

## Implementation

Calls `GET /me/joinedTeams` and returns all results. No pagination; Graph returns the full joined-teams list in a single response.
