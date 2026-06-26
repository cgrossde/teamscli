package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Team represents a Microsoft Teams team.
type Team struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
}

// Channel represents a channel within a Team.
type Channel struct {
	ID             string `json:"id"`
	DisplayName    string `json:"displayName"`
	Description    string `json:"description,omitempty"`
	MembershipType string `json:"membershipType,omitempty"`
	TeamID         string `json:"-"`
}

// ListTeams returns all teams the signed-in user has joined.
func ListTeams(ctx context.Context, c *Client) ([]Team, error) {
	raw, err := c.GetAll(ctx, "/me/joinedTeams")
	if err != nil {
		return nil, err
	}
	teams := make([]Team, 0, len(raw))
	for _, r := range raw {
		var t Team
		if err := json.Unmarshal(r, &t); err != nil {
			return nil, fmt.Errorf("decoding team: %w", err)
		}
		teams = append(teams, t)
	}
	return teams, nil
}

// ListChannels returns all channels in a team.
func ListChannels(ctx context.Context, c *Client, teamID string) ([]Channel, error) {
	raw, err := c.GetAll(ctx, "/teams/"+teamID+"/channels")
	if err != nil {
		return nil, err
	}
	channels := make([]Channel, 0, len(raw))
	for _, r := range raw {
		var ch Channel
		if err := json.Unmarshal(r, &ch); err != nil {
			return nil, fmt.Errorf("decoding channel: %w", err)
		}
		ch.TeamID = teamID
		channels = append(channels, ch)
	}
	return channels, nil
}

// ListChannelMessages returns messages for a channel, newest first, with an optional continuation link.
//
// See ListChatMessages for the $filter fallback behaviour — the same drain logic applies when
// the channel endpoint rejects createdDateTime filtering with a 400.
func ListChannelMessages(ctx context.Context, c *Client, teamID, channelID string, limit int, since, before time.Time) ([]ChatMessage, string, error) {
	if limit <= 0 {
		limit = 50
	}
	u := fmt.Sprintf("/teams/%s/channels/%s/messages?$orderby=createdDateTime+desc&$top=%d", teamID, channelID, limit)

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
			return drainMessages(ctx, c, u, since, before, limit)
		}
		return nil, "", err
	}

	var msgs []ChatMessage
	if err := json.Unmarshal(page.Value, &msgs); err != nil {
		return nil, "", fmt.Errorf("decoding channel messages: %w", err)
	}
	return msgs, page.NextLink, nil
}

// GetChannelMessage retrieves a single message from a channel.
func GetChannelMessage(ctx context.Context, c *Client, teamID, channelID, messageID string) (ChatMessage, error) {
	var msg ChatMessage
	page, err := c.GetPage(ctx, fmt.Sprintf("/teams/%s/channels/%s/messages/%s", teamID, channelID, messageID))
	if err != nil {
		return msg, err
	}
	if err := json.Unmarshal(page.Value, &msg); err != nil {
		return msg, fmt.Errorf("decoding channel message: %w", err)
	}
	return msg, nil
}

// ListChannelReplies returns all replies to a channel message.
func ListChannelReplies(ctx context.Context, c *Client, teamID, channelID, messageID string) ([]ChatMessage, error) {
	path := fmt.Sprintf("/teams/%s/channels/%s/messages/%s/replies", teamID, channelID, messageID)
	raw, err := c.GetAll(ctx, path)
	if err != nil {
		return nil, err
	}
	replies := make([]ChatMessage, 0, len(raw))
	for _, r := range raw {
		var msg ChatMessage
		if err := json.Unmarshal(r, &msg); err != nil {
			return nil, fmt.Errorf("decoding reply: %w", err)
		}
		replies = append(replies, msg)
	}
	return replies, nil
}

// ReplyToChannelMessage posts a reply to a channel message thread.
func ReplyToChannelMessage(ctx context.Context, c *Client, teamID, channelID, messageID, body, contentType string) (ChatMessage, error) {
	reqBody := map[string]any{
		"body": map[string]string{
			"contentType": contentType,
			"content":     body,
		},
	}
	path := fmt.Sprintf("/teams/%s/channels/%s/messages/%s/replies", teamID, channelID, messageID)
	var result ChatMessage
	if err := c.Post(ctx, path, reqBody, &result); err != nil {
		return result, err
	}
	return result, nil
}
