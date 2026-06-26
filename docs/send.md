# send / reply

Send a new message to a chat, or reply to an existing message.

## Usage

```
teamscli send [<text>] --to chat:<chatId> [--file <path>] [--profile <name>]
teamscli reply [<text>] --to <ref>        [--file <path>] [--profile <name>]
```

## Flags

### send

| Flag | Type | Description |
|---|---|---|
| `--to <ref>` | string | **Required.** Destination chat ref — must be `chat:<chatId>` or `chat:<8hex>` short ID |
| `--file <path>` | string | Read message body from a file instead of the positional argument |
| `--orig-id` | bool | Print full native ID in the sent confirmation instead of short ID |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

### reply

| Flag | Type | Description |
|---|---|---|
| `--to <ref>` | string | **Required.** Message ref to reply to — `chat:<id>:<msgId>`, `chat:<8hex>:<msgId>`, `channel:<8hex>:<msgId>`, or `team:<T>/channel:<C>:<msgId>` |
| `--file <path>` | string | Read reply body from a file instead of the positional argument |
| `--orig-id` | bool | Print full native ID in the sent confirmation instead of short ID |
| `--profile <name>` | string | Credential profile to use (default: the configured default profile) |

## Write allowlist

Both `send` and `reply` enforce an allowlist before making any API call. The allowlist is defined in `internal/graph/whitelist.go`:

```go
var AllowedWriteChats = map[string]bool{}
```

It is **empty by default**. You must add chat IDs by hand before the commands will work:

```go
// internal/graph/whitelist.go
var AllowedWriteChats = map[string]bool{
    "19:abc123...@thread.v2": true,
}
```

Attempting to send to an unlisted chat returns:

```
chat "19:abc..." is not in the write-allow list; add it to graph.AllowedWriteChats
[exit:1 | 2ms]
```

For `reply` in a channel thread, the allowlist checks the **channel ID**, not the chat ID.

## Message body resolution

Both commands resolve the message body in this priority order:

1. **Positional argument** — `teamscli send "Hello there" --to chat:<id>`
2. **`--file <path>`** — contents of the named file
3. **stdin** — if neither positional arg nor `--file` is given, the full stdin is read

Content type is inferred automatically: if the body (after trimming leading whitespace) starts with `<`, it is sent as `html`; otherwise as `text`.

## `send` — new chat message

Sends a new message to a chat. Only `chat:<id>` refs are accepted as `--to`; channel refs and message refs are rejected.

```sh
# Inline text
teamscli send "Hello from the agent" --to chat:19:abc123...@thread.v2

# From file
teamscli send --to chat:19:abc123...@thread.v2 --file /tmp/message.txt

# From stdin
echo "Build passed ✓" | teamscli send --to chat:19:abc123...@thread.v2
```

## `reply` — reply to an existing message

`reply` accepts two ref forms:

| `--to` value | Behaviour |
|---|---|
| `chat:<chatId>:<msgId>` or `chat:<8hex>:<msgId>` | Sends a new message to the same chat (Graph does not support threaded replies in DM/group chats) |
| `channel:<8hex>:<msgId>` or `team:<T>/channel:<C>:<msgId>` | Posts a threaded reply under the specified channel message |

```sh
# Reply in a group chat
teamscli reply "Got it, thanks" --to chat:19:abc...@thread.v2:1700000000000

# Threaded reply in a channel
teamscli reply "Deploying now" --to team:abc.../channel:19:xyz...@thread.skype:1700000000000
```

## Output

On success, both commands print a confirmation and a `read` ref for the new message:

```
sent
→ teamscli read chat:ec6c3175:1700000000001

[exit:0 | 480ms]
```

For a channel reply:

```
sent
→ teamscli read channel:5517cd71:<parentMsgId>:<replyId>

[exit:0 | 510ms]
```

Neither `send` nor `reply` support `--json`.

## Examples

```sh
# Send a plain text message
teamscli send "Deployment complete" --to chat:ec6c3175

# Send HTML content
teamscli send "<b>Alert:</b> disk at 90%" --to chat:ec6c3175

# Send a long message from a file
teamscli send --to chat:ec6c3175 --file report.html

# Pipe output of another command
teamscli history chat:ec6c3175 --json | jq ... | teamscli send --to chat:ec6c3175

# Reply in a channel thread (short ID)
teamscli reply "Done" --to channel:5517cd71:1746100000000

# Reply in a channel thread (full native IDs, backward compat)
teamscli reply "Done" --to team:fae...6a/channel:19:b3e...@thread.skype:1746100000000
```

## Implementation

- `cmd/send.go` — `NewSendCmd`, `extractChatID`, `resolveBody`, `contentType`
- `cmd/reply.go` — `NewReplyCmd`
- `internal/graph/whitelist.go` — `AllowedWriteChats`, `IsWriteAllowed`
- `internal/graph/chats.go` — `SendChatMessage`
- `internal/graph/teams.go` — `ReplyToChannelMessage`
