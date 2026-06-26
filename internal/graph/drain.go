package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// isFilterUnsupported reports whether err is a Graph 400 that indicates the
// endpoint does not support $filter on createdDateTime. Meeting-type chat
// threads (@thread.v2) return this when a date filter is applied.
func isFilterUnsupported(err error) bool {
	var he *HTTPError
	if !errors.As(err, &he) {
		return false
	}
	if he.StatusCode != 400 {
		return false
	}
	// Graph error body contains the property name and operationKind when the
	// filter is structurally rejected, e.g.:
	//   "The entity property 'createdDateTime' and operationKind 'GreaterThanOrEqual'
	//    is not allowed in $filter query."
	return strings.Contains(he.Body, "createdDateTime") ||
		strings.Contains(he.Body, "$filter")
}

// drainMessages fetches pages from baseURL (no $filter) newest-first, collects
// messages whose createdDateTime falls within [since, before), and stops once
// an entire page lies before since. Returns at most limit messages.
//
// Used as a fallback when the Graph endpoint rejects $filter on createdDateTime.
// nextLink is always empty on return — the caller should not offer pagination
// because the drain has already consumed the full window.
func drainMessages(ctx context.Context, c *Client, baseURL string, since, before time.Time, limit int) ([]ChatMessage, string, error) {
	const maxPages = 50 // safety cap; each page is typically 20–50 messages

	var result []ChatMessage
	next := baseURL

	for page := 0; page < maxPages && next != ""; page++ {
		p, err := c.GetPage(ctx, next)
		if err != nil {
			return nil, "", fmt.Errorf("draining messages: %w", err)
		}

		var batch []ChatMessage
		if err := json.Unmarshal(p.Value, &batch); err != nil {
			return nil, "", fmt.Errorf("decoding messages: %w", err)
		}

		if len(batch) == 0 {
			break
		}

		allBefore := true // will be set false if any message is within the window
		for _, m := range batch {
			ts := parseMessageTime(m.CreatedDateTime)
			if ts.IsZero() {
				continue
			}
			// Stop condition: this message is older than since — everything
			// after it (pages are newest-first) will also be older.
			if !since.IsZero() && ts.Before(since) {
				continue
			}
			allBefore = false
			if !before.IsZero() && !ts.Before(before) {
				continue
			}
			result = append(result, m)
			if len(result) >= limit {
				return result, "", nil
			}
		}

		// If every message on this page predates since, there's nothing older.
		if allBefore && !since.IsZero() {
			break
		}

		next = p.NextLink
	}

	return result, "", nil
}

// drainChatMessages is an alias for drainMessages; exists so callers in
// chats.go have a symmetric name alongside ListChatMessages.
func drainChatMessages(ctx context.Context, c *Client, baseURL string, since, before time.Time, limit int) ([]ChatMessage, string, error) {
	return drainMessages(ctx, c, baseURL, since, before, limit)
}

// parseMessageTime parses a Graph createdDateTime string (RFC3339 / ISO 8601)
// into a time.Time. Returns zero value on parse failure.
func parseMessageTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
	}
	if err != nil {
		return time.Time{}
	}
	return t
}
