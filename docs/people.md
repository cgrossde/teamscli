# people

Look up Microsoft 365 users by name, email, or UPN.

## Usage

```
teamscli people <query>
```

`<query>` is a single positional argument — a display name, email address, or UPN. **Use `"Last, First"` form for the most reliable results.** Queries in `"First Last"` order are automatically retried as `"Last, First"` when the initial search returns no results.

## Flags

| Flag | Type | Description |
|---|---|---|
| `--json` | bool | Emit NDJSON output (one object per line) |
| `--orig-id` | bool | Use native Graph IDs in drill-down hints instead of short IDs (no effect on JSON) |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

## Lookup strategy

`people` uses a two-step lookup that avoids requiring `Directory.Read.All` or a `ConsistencyLevel: eventual` header:

1. **`/me/people`** — returns contacts and colleagues ranked by relevance to the signed-in user (interaction history, org proximity). Results include people outside the directory (guests, external contacts).
2. **`/users?$filter=startsWith(displayName,'<query>')`** — a standard filter query against the tenant directory.

Results from both steps are merged and deduplicated by AAD object ID. At most 10 results are returned. Step 1 failure is non-fatal; if step 1 returns no results, step 2 must succeed.

## Matching behaviour

The Graph endpoints match against display-name tokens. Most Exchange tenants store
names as `Surname, Givenname` (e.g. `"Smith, Jane"`), so queries in that form reliably
match against both the `/me/people` and `$filter=startsWith` steps.

Queries in `"First Last"` order are automatically retried as `"Last, First"` when the
initial search returns no results — so `teamscli people "Jane Smith"` falls back to
`teamscli people "Smith, Jane"` transparently.

Preferred query forms:
| Form | Example | Notes |
|---|---|---|
| Last name only | `teamscli people smith` | Matches all Smiths |
| `"Last, First"` | `teamscli people "Smith, Jane"` | Most reliable for a specific person |
| Email / UPN | `teamscli people jane.smith@example.com` | Exact match |
| `"First Last"` | `teamscli people "Jane Smith"` | Auto-retried as `"Smith, Jane"` |

For broader search across all display-name fields, use:
```sh
teamscli search --users "Jane Smith"
```
This queries `/users?$search=` with `ConsistencyLevel: eventual` and supports
partial matching across `displayName`, `mail`, and `userPrincipalName`.

## Output format

### Plain text

One block per user. Job title is shown in brackets when present. Each result includes a drill-down hint:

```
Alice Müller  alice.mueller@contoso.com  [Senior Engineer]
    → teamscli read user:c94894b7
Bob Kaufmann  bob.kaufmann@contoso.com
    → teamscli read user:bob.kaufmann@contoso.com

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
  "jobTitle":          "string or empty"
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

Note: `department` is present in the struct but not emitted by the `people` command's JSON formatter, which selects only the five fields above.

## Examples

```sh
# Last name — reliable, matches all people with that surname
teamscli people smith

# "Last, First" — most reliable for a specific person
teamscli people "Smith, Jane"

# Email address
teamscli people jane.smith@example.com

# "First Last" — automatically retried as "Smith, Jane" on no results
teamscli people "Jane Smith"

# JSON output for scripting
teamscli people "smith" --json | jq .userPrincipalName

# Pipe into read for full profile
teamscli people smith --json | jq -r '.short_id' | xargs teamscli read

# Broader search when people returns no results
teamscli search --users "Jane Smith"
```

## Implementation

- `cmd/people.go` — `NewPeopleCmd`, `personText`, `personJSON`
- `internal/graph/people.go` — `SearchPeople` (two-step merge), `GetUser` (single lookup by UPN/email)

Graph scopes used: `People.Read` (step 1), `User.Read.All` or `Directory.Read.All` is not required (step 2 uses `$filter=startsWith` which works with `User.ReadBasic.All`).
