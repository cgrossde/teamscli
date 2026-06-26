# me

Print the identity of the currently authenticated user.

## Usage

```
teamscli me [flags]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--json` | false | Emit NDJSON output instead of plain text |
| `--orig-id` | false | Use native Graph ID in plain-text output instead of short ID (no effect on JSON) |
| `--profile` | *(default profile)* | Credential profile to use |

## Output format

Plain text prints display name, UPN, and MRI on one line, followed by job title if set:

```
Ada Lovelace    ada.lovelace@example.com    MRI: 8:orgid:3f2504e0-4f89-11d3-9a0c-0305e82c3301    short_id: user:c94894b7
Software Engineer
```

Fields:
- Column 1: display name
- Column 2: user principal name (UPN / email)
- Column 3: Teams MRI in `8:orgid:<AAD object id>` form
- Line 2: job title (omitted when empty)

## JSON schema

One JSON object is emitted (no newline envelope; standard NDJSON):

| Field | Type | Notes |
|---|---|---|
| `id` | string | AAD object ID (GUID) |
| `short_id` | string | Short ID, e.g. `user:c94894b7` |
| `displayName` | string | Full display name |
| `userPrincipalName` | string | UPN / login email |
| `mail` | string | SMTP address; may differ from UPN |
| `jobTitle` | string | Empty string when not set |

```json
{"id":"3f2504e0-4f89-11d3-9a0c-0305e82c3301","short_id":"user:c94894b7","displayName":"Ada Lovelace","userPrincipalName":"ada.lovelace@example.com","mail":"ada.lovelace@example.com","jobTitle":"Software Engineer"}
```

## Implementation

Calls `GET /me` with `$select=id,displayName,userPrincipalName,mail,jobTitle`. No pagination; single object response.
