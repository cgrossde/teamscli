package planea

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
)

// ─── wire types (match the CSA /api/v1/teams/<id>/channels/<id> JSON) ─────────

type channelPostsResponse struct {
	ReplyChains       []channelReplyChain `json:"replyChains"`
	HasMore           bool                `json:"hasMore"`
	ContinuationToken string              `json:"continuationToken"`
}

type channelReplyChain struct {
	ID       string               `json:"id"`
	Messages []csaChannelMessage  `json:"messages"`
	Replies  []csaChannelMessage  `json:"replies"`
	Message  *csaChannelMessage   `json:"message"`
}

// csaChannelMessage is the raw wire shape of a channel message returned by
// the CSA endpoint.  It extends the IC3 "Message" shape.
type csaChannelMessage struct {
	ID                    string              `json:"id"`
	MessageType           string              `json:"messageType"`
	Type                  string              `json:"type"`
	Content               string              `json:"content"`
	From                  string              `json:"from"`
	IMDisplayName         string              `json:"imDisplayName"`
	FromDisplayNameInToken string             `json:"fromDisplayNameInToken"`
	FromGivenNameInToken  string              `json:"fromGivenNameInToken"`
	FromFamilyNameInToken string              `json:"fromFamilyNameInToken"`
	ComposeTime           string              `json:"composeTime"`
	OriginalArrivalTime   string              `json:"originalArrivalTime"`
	ParentMessageID       string              `json:"parentMessageId"`
	SequenceID            int64               `json:"sequenceId"`
	ContainerID           string              `json:"containerId"`
	Properties            *csaMessageProps    `json:"properties,omitempty"`
}

type csaMessageProps struct {
	// Emotions is the reactions array. The server sends it as a JSON array
	// of objects with at minimum "key" (emoji name) and "users" (array of
	// user objects).  We decode just enough to populate graph.Reaction.
	Emotions json.RawMessage `json:"emotions,omitempty"`
	Subject  string          `json:"subject,omitempty"`
}

// csaEmotion is one reaction entry in properties.emotions.
type csaEmotion struct {
	Key string `json:"key"`
}

// FetchChannelMessages fetches channel posts (with their reply chains) from
// the Plane A CSA endpoint and returns them as a flat []graph.ChatMessage
// slice ordered root-first, with replies immediately following their parent.
//
// pageSize controls how many reply chains to fetch (default 20, server max
// ~100).  since/before are applied client-side after the fetch — the CSA
// endpoint does not support server-side date filtering.  nextCursor is a
// continuation token (the raw pageSize+lastModifiedTime query) that the
// caller can pass back to get the next page; it is empty when hasMore==false.
//
// The flattening loop explicitly sets ReplyToID on each reply to the parent
// root message's ID (root messages get ReplyToID="").
func FetchChannelMessages(
	ctx context.Context,
	c *Client,
	profile string,
	teamID, channelID string,
	pageSize int,
	since, before time.Time,
	cursor string,
) (msgs []graph.ChatMessage, nextCursor string, err error) {
	snap := NewSnapshotManager(profile, c)
	me, err := snap.Get(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("get Plane A snapshot: %w", err)
	}
	region := me.Region
	if region == "" {
		region = defaultRegion
	}

	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 50 {
		pageSize = 50
	}

	var path string
	if cursor != "" {
		// Caller is continuing a prior page: use the cursor as the full path.
		path = cursor
	} else {
		// The CSA endpoint uses thread-format team IDs (e.g. "19:…@thread.skype"),
		// not the GUID format that Graph returns.  Look up the CSA team ID from the
		// me snapshot's channel→team map.  Fall back to the passed teamID if not
		// found (e.g. when the snapshot is stale or the channel is not listed).
		csaTeamID := teamID
		if me.ChannelTeams != nil {
			if t, ok := me.ChannelTeams[channelID]; ok {
				csaTeamID = t
			}
		}
		if csaTeamID == teamID {
			// Snapshot didn't have it — refresh once and retry.
			refreshed, rerr := snap.Refresh(ctx)
			if rerr == nil && refreshed.ChannelTeams != nil {
				if t, ok := refreshed.ChannelTeams[channelID]; ok {
					csaTeamID = t
				}
			}
		}
		path = fmt.Sprintf(
			"/api/csa/%s/api/v1/teams/%s/channels/%s?pageSize=%d",
			region, csaTeamID, channelID, pageSize,
		)
	}

	raw, err := c.GetRaw(ctx, path)
	if err != nil {
		return nil, "", fmt.Errorf("fetch channel messages: %w", err)
	}

	var resp channelPostsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", fmt.Errorf("decode channel messages: %w", err)
	}

	msgs = make([]graph.ChatMessage, 0, len(resp.ReplyChains)*2)

	for _, chain := range resp.ReplyChains {
		// Collect the messages from this chain.  nakasyou's flattenChannelMessages
		// shows the server sends one of three shapes:
		//   chain.messages (batch with root + replies),
		//   chain.replies  (replies-only variant),
		//   chain.message  (single-message variant).
		// We handle all three, but treat chain.messages specially: the first
		// element is the root post and the rest are replies.
		switch {
		case len(chain.Messages) > 0:
			root := csaToGraphMessage(chain.Messages[0], "")
			applyDateFilter(&root, since, before)
			if root.ID != "" {
				msgs = append(msgs, root)
			}
			for _, rep := range chain.Messages[1:] {
				m := csaToGraphMessage(rep, chain.Messages[0].ID)
				applyDateFilter(&m, since, before)
				if m.ID != "" {
					msgs = append(msgs, m)
				}
			}

		case len(chain.Replies) > 0:
			// Replies-only — use chain.ID as the parent.
			for _, rep := range chain.Replies {
				parentID := chain.ID
				if rep.ParentMessageID != "" {
					parentID = rep.ParentMessageID
				}
				m := csaToGraphMessage(rep, parentID)
				applyDateFilter(&m, since, before)
				if m.ID != "" {
					msgs = append(msgs, m)
				}
			}

		case chain.Message != nil:
			root := csaToGraphMessage(*chain.Message, "")
			applyDateFilter(&root, since, before)
			if root.ID != "" {
				msgs = append(msgs, root)
			}
		}
	}

	if resp.HasMore {
		if resp.ContinuationToken != "" {
			// URL-encode the token value — it is base64 and may contain +, =, /
			// which must be percent-encoded to survive the round-trip through the
			// shell and back into http.NewRequestWithContext.
			nextCursor = fmt.Sprintf("%s&continuationToken=%s", path, url.QueryEscape(resp.ContinuationToken))
		} else {
			nextCursor = path
		}
	}

	return msgs, nextCursor, nil
}

// GetChannelMessage fetches a single channel message (root post) by ID using
// Plane A, expanding its reply chain.  Returns the root message and all
// replies with ReplyToID set.
func GetChannelMessage(
	ctx context.Context,
	c *Client,
	profile string,
	teamID, channelID, messageID string,
) (root graph.ChatMessage, replies []graph.ChatMessage, err error) {
	// The CSA endpoint does not offer a single-message GET; fetch the page
	// and scan for the matching chain.
	msgs, _, err := FetchChannelMessages(ctx, c, profile, teamID, channelID, 50, time.Time{}, time.Time{}, "")
	if err != nil {
		return root, nil, err
	}

	// Find the root message.
	for _, m := range msgs {
		if m.ID == messageID && m.ReplyToID == "" {
			root = m
			break
		}
	}
	if root.ID == "" {
		return root, nil, fmt.Errorf("message %s not found in channel", messageID)
	}

	// Collect replies.
	for _, m := range msgs {
		if m.ReplyToID == messageID {
			replies = append(replies, m)
		}
	}

	return root, replies, nil
}

// GetChannelReply finds a specific reply within a channel thread.
// Returns the root message and the target reply.
func GetChannelReply(
	ctx context.Context,
	c *Client,
	profile string,
	teamID, channelID, messageID, replyID string,
) (root graph.ChatMessage, reply graph.ChatMessage, err error) {
	root, replies, err := GetChannelMessage(ctx, c, profile, teamID, channelID, messageID)
	if err != nil {
		return root, reply, err
	}

	for _, r := range replies {
		if r.ID == replyID {
			return root, r, nil
		}
	}
	return root, reply, fmt.Errorf("reply %s not found in thread %s", replyID, messageID)
}

// ─── mapping helpers ──────────────────────────────────────────────────────────

// csaToGraphMessage converts a csaChannelMessage to a graph.ChatMessage.
// parentID is the root message ID; pass "" for root posts.
func csaToGraphMessage(src csaChannelMessage, parentID string) graph.ChatMessage {
	if src.ID == "" {
		return graph.ChatMessage{}
	}
	// Drop thread-activity system messages (membership changes, role updates, etc.).
	// They have no user content and no meaningful sender.
	if strings.HasPrefix(src.MessageType, "ThreadActivity/") {
		return graph.ChatMessage{}
	}
	// Drop ghost messages: empty content with no resolvable sender (deleted posts,
	// internal Teams markers).
	hasName := src.IMDisplayName != "" || src.FromDisplayNameInToken != "" ||
		src.FromGivenNameInToken != "" || src.FromFamilyNameInToken != ""
	if src.Content == "" && !hasName {
		return graph.ChatMessage{}
	}

	m := graph.ChatMessage{
		ID:          src.ID,
		ReplyToID:   parentID,
		MessageType: normaliseMessageType(src.MessageType, src.Type),
		Body: graph.MessageBody{
			ContentType: "html",
			Content:     src.Content,
		},
	}

	// Timestamp: prefer OriginalArrivalTime (server-set), fall back to ComposeTime.
	m.CreatedDateTime = src.OriginalArrivalTime
	if m.CreatedDateTime == "" {
		m.CreatedDateTime = src.ComposeTime
	}
	// CSA timestamps are millisecond epoch integers as strings in some
	// responses.  Convert to ISO-8601 if needed so graph formatters parse them.
	m.CreatedDateTime = normaliseTimestamp(m.CreatedDateTime)

	// Sender: pick the best available display name.
	displayName := src.IMDisplayName
	if displayName == "" {
		displayName = src.FromDisplayNameInToken
	}
	if displayName == "" && (src.FromGivenNameInToken != "" || src.FromFamilyNameInToken != "") {
		displayName = strings.TrimSpace(src.FromGivenNameInToken + " " + src.FromFamilyNameInToken)
	}
	if displayName == "" {
		// Fall back to extracting from the MRI URL.
		displayName = mriFromURL(src.From)
	}
	m.From = graph.MessageFrom{
		User: &graph.FromUser{DisplayName: displayName},
	}

	// Reactions from properties.emotions.
	if src.Properties != nil && len(src.Properties.Emotions) > 0 {
		m.Reactions = decodeEmotions(src.Properties.Emotions)
	}

	return m
}

// normaliseMessageType maps CSA message type strings to the values
// graph.IsSystemEvent and graph.MessageTypeFields expect.
// CSA uses "RichText/Html", "Text", "ThreadActivity/…", etc.
func normaliseMessageType(messageType, typField string) string {
	switch messageType {
	case "RichText/Html", "Text", "RichText/Sticker":
		return "message"
	case "":
		if typField == "Message" || typField == "" {
			return "message"
		}
		return typField
	default:
		// Pass through thread activity types and anything unknown.
		return messageType
	}
}

// normaliseTimestamp converts a CSA timestamp to ISO-8601 form.
// CSA returns timestamps in one of:
//   - ISO-8601 (already correct)
//   - Unix milliseconds as a decimal string (e.g. "1717000000000")
func normaliseTimestamp(s string) string {
	if s == "" {
		return s
	}
	// If it starts with a digit and has no '-' or 'T', assume epoch millis.
	if len(s) >= 10 && s[0] >= '0' && s[0] <= '9' && !strings.ContainsAny(s, "-T") {
		var ms int64
		for _, ch := range s {
			if ch < '0' || ch > '9' {
				return s // not a pure integer — return as-is
			}
			ms = ms*10 + int64(ch-'0')
		}
		t := time.UnixMilli(ms).UTC()
		return t.Format(time.RFC3339)
	}
	return s
}

// decodeEmotions converts the raw properties.emotions JSON into
// []graph.Reaction.  Unknown formats are silently skipped.
func decodeEmotions(raw json.RawMessage) []graph.Reaction {
	var emotions []csaEmotion
	if err := json.Unmarshal(raw, &emotions); err != nil {
		return nil
	}
	out := make([]graph.Reaction, 0, len(emotions))
	for _, e := range emotions {
		if e.Key != "" {
			out = append(out, graph.Reaction{ReactionType: e.Key})
		}
	}
	return out
}

// applyDateFilter zeroes out m.ID (signalling "skip this message") when the
// message falls outside the since/before window.  Called after csaToGraphMessage
// so the timestamp is already normalised.
func applyDateFilter(m *graph.ChatMessage, since, before time.Time) {
	if since.IsZero() && before.IsZero() {
		return
	}
	if m.CreatedDateTime == "" {
		return
	}
	t, err := time.Parse(time.RFC3339, m.CreatedDateTime)
	if err != nil {
		// Try the 7-decimal-place Teams format.
		t, err = time.Parse("2006-01-02T15:04:05.9999999Z", m.CreatedDateTime)
		if err != nil {
			return // unparseable — leave the message in
		}
	}
	if !since.IsZero() && t.Before(since) {
		m.ID = ""
	}
	if !before.IsZero() && t.After(before) {
		m.ID = ""
	}
}
