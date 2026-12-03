# people

Look up Microsoft 365 users by name, email, or UPN.

## Usage

```
teamscli people <query> [--limit N]
```

`<query>` is one display name, partial name, email/UPN, alias, or
organization-specific identifier. Both `"First Last"` and `"Last, First"` are
supported; no client-side name rewriting is performed. Unquoted words are
joined, so `teamscli people Alice Smith` equals `teamscli people "Alice Smith"`.
An empty query is rejected before any API call.

## Flags

| Flag | Type | Description |
|---|---|---|
| `--limit N` | int | Maximum users to return (default 10) |
| `--json` | bool | Emit NDJSON output (one object per line) |
| `--orig-id` | bool | Use native Graph IDs in drill-down hints instead of short IDs (no effect on JSON) |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

## Lookup strategy

`people` runs two independent directory searches concurrently and always merges them:

1. **Teams Plane A `searchV2`** — ranked by Teams interaction relevance; also
   handles aliases and organization-specific identifiers. Non-user rows such as
   groups and bots are removed.
2. **Graph `/users?$search=`** — searches `displayName`, `mail`, and
   `userPrincipalName` with `ConsistencyLevel: eventual` and the existing
   `User.ReadBasic.All` scope.

Results are deduplicated by AAD object ID. Hits present in both sources keep
Plane A order and gain Graph fields such as `jobTitle`. Results are grouped by
match quality, case-insensitive:

1. **Exact** — display name, mail, or UPN equals the query. Keeps a precisely
   named person from being hidden by noisy Plane A results.
2. **Whole word** — every query word is a whole word of the display name or of
   the mail/UPN local part. `smith` matches "Smith, Alice" and `dana.smith@…`,
   not "Smithson" or "Smithers".
3. **Other** — substring, alias, or fuzzy matches.

Within a group: shared hits in Plane A order, then Plane-A-only, then
Graph-only. Plane A gets 10 seconds; a failure or timeout is visible on stderr
and degrades to Graph-only. A Graph failure likewise degrades to Plane-A-only.

## Query forms

| Form | Example | Notes |
|---|---|---|
| Last name only | `teamscli people smith` | Matches all Smiths |
| `"Last, First"` | `teamscli people "Smith, Alice"` | Graph handles stored directory order |
| Email / UPN | `teamscli people alice.smith@contoso.com` | Precise Graph and Plane A match |
| `"First Last"` | `teamscli people "Alice Smith"` | Supported directly by both sources |
| Partial tokens | `teamscli people "al smi"` | Plane A relevance ranking is useful |

`teamscli search --users <query>` invokes this exact lookup and formatter. Its
user default is also 10; explicitly supplied `search --limit` overrides it.

## Output format

### Plain text

One block per user. Job title and department are shown in brackets when present,
so people with the same name can be told apart. Each result includes a drill-down hint:

```
Alice Smith  alice.smith@contoso.com  [Senior Engineer · Platform]
    → teamscli read user:c94894b7
Bob Jones  bob.jones@contoso.com  [Finance]
    → teamscli read user:ec6c3175

[exit:0 | 280ms]
```

### JSON mode (`--json`)

One NDJSON object per user. No `[exit:N | Xms]` footer.

## JSON schema

```json
{
  "id":                "string — AAD object ID",
  "short_id":          "string — e.g. `user:c94894b7`",
  "displayName":       "string",
  "userPrincipalName": "string",
  "mail":              "string or empty",
  "jobTitle":          "string or empty",
  "department":        "string or empty — Plane A, else Graph"
}
```

Fields map directly to the `graph.User` struct (`internal/graph/people.go`):

```go
type User struct {
    ID                string `json:"id"`
    DisplayName       string `json:"displayName"`
    UserPrincipalName string `json:"userPrincipalName"`
    Mail              string `json:"mail,omitempty"`
    JobTitle          string `json:"jobTitle,omitempty"`
    Department        string `json:"department,omitempty"`
}
```

## Examples

```sh
# Last name — reliable, matches all people with that surname
teamscli people smith

# Stored display-name order
teamscli people "Smith, Alice"

# Email address
teamscli people alice.smith@contoso.com

# Given-name-first order
teamscli people "Alice Smith"

# JSON output for scripting
teamscli people "smith" --json | jq .userPrincipalName

# Pipe into read for full profile
teamscli people smith --json | jq -r '.short_id' | xargs teamscli read

# Equivalent search command
teamscli search --users "Alice Smith"
```

## Implementation

- `cmd/people.go` — shared text/NDJSON formatter
- `cmd/userlookup.go` — concurrent two-source lookup and merge
- `internal/graph/people.go` — `SearchUsers` and `GetUser`
- `internal/planea/profile.go` — `SearchUsers` (`searchV2`)

No new Graph scope is required; Graph search uses `User.ReadBasic.All`.
