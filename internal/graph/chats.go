package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Chat represents a Microsoft Teams chat conversation.
type Chat struct {
	ID                  string       `json:"id"`
	ChatType            string       `json:"chatType"`
	Topic               string       `json:"topic,omitempty"`
	LastUpdatedDateTime string       `json:"lastUpdatedDateTime,omitempty"`
	Members             []ChatMember `json:"members,omitempty"`
}

// ChatMember is a participant in a chat.
type ChatMember struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName,omitempty"`
	Email       string `json:"email,omitempty"`
	ODataType   string `json:"@odata.type,omitempty"`
}

// ListChats returns one page of chats (up to 20) for the signed-in user.
// cursor, when non-empty, is a raw nextLink URL from a prior call.
// Returns chats, a nextLink for the next page (empty if last), and any error.
func ListChats(ctx context.Context, c *Client, chatType string, since time.Time, cursor string) ([]Chat, string, error) {
	var u string
	if cursor != "" {
		u = cursor
	} else {
		// $top=20 → single page, ~1s. $expand=members for 1:1 display names.
		// $orderby=lastUpdatedDateTime is not supported by Graph — sort client-side.
		u = "/me/chats?$top=20&$select=id,chatType,topic,lastUpdatedDateTime&$expand=members"
		var filterParts []string
		if chatType != "" {
			filterParts = append(filterParts, fmt.Sprintf("chatType eq '%s'", chatType))
		}
		if !since.IsZero() {
			filterParts = append(filterParts, fmt.Sprintf("lastUpdatedDateTime ge %s", since.UTC().Format(time.RFC3339)))
		}
		if len(filterParts) > 0 {
			u += "&$filter=" + url.QueryEscape(strings.Join(filterParts, " and "))
		}
	}

	page, err := c.GetPage(ctx, u)
	if err != nil {
		return nil, "", err
	}

	var rawItems []json.RawMessage
	if len(page.Value) > 0 {
		if err := json.Unmarshal(page.Value, &rawItems); err != nil {
			return nil, "", fmt.Errorf("decoding chats: %w", err)
		}
	}

	chats := make([]Chat, 0, len(rawItems))
	for _, r := range rawItems {
		var ch Chat
		if err := json.Unmarshal(r, &ch); err != nil {
			return nil, "", fmt.Errorf("decoding chat: %w", err)
		}
		chats = append(chats, ch)
	}

	// Sort this page by lastUpdatedDateTime descending.
	sort.Slice(chats, func(i, j int) bool {
		return chats[i].LastUpdatedDateTime > chats[j].LastUpdatedDateTime
	})

	return chats, page.NextLink, nil
}

// GetChat retrieves a single chat by ID, expanding its members.
func GetChat(ctx context.Context, c *Client, chatID string) (Chat, error) {
	var ch Chat
	page, err := c.GetPage(ctx, "/me/chats/"+chatID+"?$expand=members")
	if err != nil {
		return ch, err
	}
	if err := json.Unmarshal(page.Value, &ch); err != nil {
		return ch, fmt.Errorf("decoding chat: %w", err)
	}
	return ch, nil
}

// ListChatMessages returns messages for a chat, newest first, with an optional continuation link.
//
// When since or before is set, the function first attempts server-side $filter. Meeting-type
// chats (IDs containing @thread.v2) do not support $filter on createdDateTime; on a 400
// response the function falls back to client-side filtering: it drains pages newest-first,
// stopping once all messages on a page predate since, and returns only messages in the window.
// In fallback mode nextLink is empty (the drain is complete by definition).
func ListChatMessages(ctx context.Context, c *Client, chatID string, limit int, since, before time.Time) ([]ChatMessage, string, error) {
	if limit <= 0 {
		limit = 50
	}
	u := fmt.Sprintf("/me/chats/%s/messages?$orderby=createdDateTime+desc&$top=%d", chatID, limit)

	var filterParts []string
	if !since.IsZero() {
		filterParts = append(filterParts, fmt.Sprintf("createdDateTime ge %s", since.UTC().Format(time.RFC3339)))
	}
	if !before.IsZero() {
		filterParts = append(filterParts, fmt.Sprintf("createdDateTime le %s", before.UTC().Format(time.RFC3339)))
	}

	withFilter := u
	if len(filterParts) > 0 {
		withFilter += "&$filter=" + url.QueryEscape(strings.Join(filterParts, " and "))
	}

	page, err := c.GetPage(ctx, withFilter)
	if err != nil {
		if isFilterUnsupported(err) {
			return drainChatMessages(ctx, c, u, since, before, limit)
		}
		return nil, "", err
	}

	var msgs []ChatMessage
	if err := json.Unmarshal(page.Value, &msgs); err != nil {
		return nil, "", fmt.Errorf("decoding chat messages: %w", err)
	}
	return msgs, page.NextLink, nil
}

// ListChatMessagesCursor fetches the next page of chat messages from a nextLink cursor.
func ListChatMessagesCursor(ctx context.Context, c *Client, cursor string) ([]ChatMessage, string, error) {
	page, err := c.GetPage(ctx, cursor)
	if err != nil {
		return nil, "", err
	}
	var msgs []ChatMessage
	if err := json.Unmarshal(page.Value, &msgs); err != nil {
		return nil, "", fmt.Errorf("decoding chat messages: %w", err)
	}
	return msgs, page.NextLink, nil
}

// GetChatMessage retrieves a single message from a chat.
func GetChatMessage(ctx context.Context, c *Client, chatID, messageID string) (ChatMessage, error) {
	var msg ChatMessage
	if err := c.Get(ctx, fmt.Sprintf("/me/chats/%s/messages/%s", chatID, messageID), &msg); err != nil {
		return msg, err
	}
	return msg, nil
}

// SendChatMessage posts a new message to a chat.
func SendChatMessage(ctx context.Context, c *Client, chatID, body, contentType string) (ChatMessage, error) {
	reqBody := map[string]any{
		"body": map[string]string{
			"contentType": contentType,
			"content":     body,
		},
	}
	var msg ChatMessage
	if err := c.Post(ctx, "/me/chats/"+chatID+"/messages", reqBody, &msg); err != nil {
		return msg, err
	}
	return msg, nil
}

// ChatDisplayName returns a human-readable label for a chat.
func ChatDisplayName(ch Chat) string {
	if ch.Topic != "" {
		return ch.Topic
	}
	names := make([]string, 0, 3)
	for _, m := range ch.Members {
		if m.DisplayName != "" {
			names = append(names, m.DisplayName)
		}
		if len(names) == 3 {
			break
		}
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	return ch.ID
}

// ChatSearchHaystack returns a lower-cased string that joins the chat topic and
// every member display name with a null-byte separator, suitable for substring
// matching. Unlike ChatDisplayName it never truncates the member list and never
// falls back to the chat ID. Used only in the Graph fallback path of searchChats.
func ChatSearchHaystack(ch Chat) string {
	parts := make([]string, 0, 1+len(ch.Members))
	parts = append(parts, ch.Topic)
	for _, m := range ch.Members {
		if m.DisplayName != "" {
			parts = append(parts, m.DisplayName)
		}
	}
	return strings.ToLower(strings.Join(parts, "\x00"))
}
