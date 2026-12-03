# teamscli — Agent Coding Instructions

## Before you do anything

**Read these three files first — every time, before planning or writing code:**

- **`ARCHITECTURE.md`** — two-layer model (Layer 1: cmd/ returns `(string, error)`; Layer 2: output/, overflow, footer), entity model, `<ref>` grammar, Graph endpoint catalogue, output contract, JSON mode design. You must understand the layer boundary before adding any command.
- **`CODING-INSTRUCTIONS.md`** — Go style, error handling patterns, how to structure `RunE`, flag conventions, testing rules. Follow it; don't invent alternatives.
- **`docs/<command>.md`** — per-command flag reference and JSON schemas. Read the relevant doc before touching a command. The docs are the source of truth for output shape and pagination contract.

---

## Project purpose

`teamscli` is a Unix CLI that gives an AI agent programmatic access to Microsoft Teams and Outlook Calendar, using the **delegated Microsoft Graph API** with a PKCE browser flow. No app registration, no admin involvement, no client secrets.

The intended caller is an LLM agent. Every design decision must serve that caller first.

---

## Known Graph API quirks

- **`/me/chats` does not support `$orderby`** — sort client-side after fetching.
- **Recording/call system messages arrive as `messageType=unknownFutureValue`** (not `systemEventMessage`). Inspect `eventDetail[@odata.type]` to discriminate event types.
- **Chat IDs contain colons** (e.g. `19:meeting_...@thread.v2`). The ref parser disambiguates by checking whether the suffix after the last `:` is all-decimal (message IDs) or not (part of the chat ID).
- **Plane A `orgChart`**: entries with `managerLevel >= 1` form the manager chain; `managerLevel == 0` are `direct_reports`. The subject's own entry (level 0) is excluded. Both arrays are omitted gracefully when Plane A is unavailable.
- **Transcript scopes are opt-in.** `OnlineMeetings.Read` and `OnlineMeetingTranscript.Read.All` are not in the compiled-in defaults. Users add them to `TEAMSCLI_SCOPES`; without them, `meetings transcript` falls back to the browser path for event/join-URL/chat refs. `transcript:` refs have no browser equivalent.
- **JoinWebUrl filter needs double encoding.** Decode the calendar join URL, percent-encode it, build `JoinWebUrl eq '…'`, then percent-encode the whole expression again leaving `=` and `'` safe. See `JoinWebURLFilter` in `internal/graph/transcripts.go`.
- **Online meeting IDs are opaque base64** (often start with `MS…`), not calendar event IDs (`AAMk…`). Do not assume they are interchangeable.
- **Recurring meetings share one online meeting.** Filter listed transcripts by `createdDateTime` UTC date to pick the occurrence.
- **Transcript tenant errors**: `403` + `GraphAccessToTranscriptsDisabled` means an admin disabled Graph transcript access; `403` + `SpeakerAttributionNotAllowed` means retry with the unattributed `Accept` header.

---

## Adding a new command

### Testing rules — keychain and network isolation

**NEVER call Layer 1 functions directly in tests when those functions will reach `keychain.ResolveDefault()` or `keychain.Load()`.** The developer's real keychain may have live credentials; a test that stumbles through to Graph API calls will make real network requests.

The correct boundary for Layer 1 tests is the **first deterministic failure that does not involve the keychain or network**:
- Argument/flag parsing errors — always safe; fired before any keychain call.
- Write-allowlist rejection — safe; fired before any API call. Choose a chat ID that guarantees rejection.

When you need to test behaviour that requires credentials or a Graph API response, use a local `httptest.Server`. Never test against the real keychain or the real Graph API.

### Checklist

Before a command is considered complete:

- [ ] Exits 0 on success, non-zero on all failure paths
- [ ] Writes only to `c.OutOrStdout()`, never `os.Stdout`
- [ ] All errors include corrective guidance (`run: teamscli auth login ...`)
- [ ] `[exit:N | Xms]` footer on every response (handled by `WrapWithPresenter`)
- [ ] `--help` implemented with complete flag documentation
- [ ] `Long` field used for extended description; `Example` field for concrete examples
- [ ] Tests using real Keychain save and restore prior state in `t.Cleanup`
- [ ] Layer 1 function returns `(string, error)` — no direct I/O
- [ ] `WrapWithPresenter` called in `main.go`'s `buildRoot`
- [ ] `--profile` flag is optional; resolve via `keychain.ResolveDefault()` when empty — never `MarkFlagRequired("profile")`
- [ ] Results referencing sub-resources include `→ teamscli <cmd> <ref>` drill-down hints
- [ ] Paginated commands: plain-text footer emits a complete next-page command with all active flags reconstructed
- [ ] Layer 1 tests never reach `keychain.ResolveDefault()` or `keychain.Load()`

If the command has structured output, also add `--json`:

- [ ] `--json` flag registered on the command (not globally)
- [ ] Layer 1 returns NDJSON string when `flags.JSON` is true — one object per line, no footer
- [ ] Errors in JSON mode: written to `cmd.ErrOrStderr()`, return `errAlreadyPresented`
- [ ] Paginated commands: emit `{"_pagination": {...}}` trailer when more pages exist
- [ ] Tests for the JSON formatter: field names, pagination trailer, source labelling

If the command has human-readable terminal output, also add `--pretty`:

- [ ] `--pretty` flag registered on the command
- [ ] Layer 1 returns ANSI-formatted string when `flags.Pretty` is true
- [ ] ANSI output is not subject to the output stability contract

### Presenter patterns

**`WrapWithPresenter`** (most commands): command writes to `c.OutOrStdout()`, presenter captures it and emits the footer. Gives help-on-error automatically. Wire in `buildRoot`.

**Inline presenter** (streaming commands: `auth login`, `auth reauth`): RunE is built in `main.go`, writes directly to stdout, emits footer once at exit via `output.Format`. No automatic help-on-error.

---

## Privacy rule — MUST apply everywhere

**Never use real company names, real user names, real email addresses, real chat/message/channel IDs, real MRIs, real SharePoint tenant URLs, or real UUIDs in any of the following:**

- Source code: comments, test fixtures, constants, string literals
- Documentation and skill files
- README and all `docs/` files
- Commit messages and PR descriptions

This applies when **writing new content AND when editing existing content** — replace any real identifiers encountered with the fictional equivalents below.

Use fictional placeholders only:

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
| GitHub URLs in examples | `https://github.com/example-org/example-repo` |


## Releasing

Releases are published on this repository (tag `v<version>`) and installed with `brew install cgrossde/tap/teamscli`. They are cut locally; there is no CI workflow.

```sh
git tag v<version>
git push origin master v<version>
GITHUB_TOKEN=$(gh auth token) goreleaser release --clean --release-notes <notes.md>   # build, sign, notarize, release, update the cask
```

Release notes are written by hand (keep the file outside the repo); `--release-notes` replaces goreleaser's commit list. Write them for someone who only installs teamscli and knows nothing of its internals:

- One `##` section per user-visible change, titled by what the user gets ("Better people search"), not by internals ("Plane A").
- Say what changed and what the user does about it, with the exact command. Explain any internal term in a few words or leave it out.
- Mark behavior changes with **Changed:** and give the way back (e.g. the flag to pass).
- Include upgrade steps when something needs action, and always the line `brew upgrade --cask cgrossde/tap/teamscli`.
- End with `**Full Changelog**: https://github.com/cgrossde/teamscli/compare/<previous>...<this>`.
- Title: `teamscli v<version>: <the one or two headline changes>`.

- `scripts/local-sign.sh` is the goreleaser build hook that signs and notarizes each binary. It refuses to build an unsigned release; snapshot builds skip it.
- Signing settings come from `~/.config/apple-release.env` on the release machine (shared with the other apps): the Developer ID identity and the App Store Connect API key for notarytool. Exported `LOCAL_SIGN_IDENTITY` / `NOTARY_*` variables override it.
- goreleaser creates the GitHub release with a changelog and pushes `Casks/teamscli.rb` to `cgrossde/homebrew-tap`; the token needs write access to both repositories.
