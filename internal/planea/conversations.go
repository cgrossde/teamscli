package planea

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Conversation is a single chatsvc conversation entry.
// Only chats and meeting chats (threadProperties.threadType "chat" or
// "meeting") are returned by ListAllConversations; channel threads ("space",
// "topic") and system streams (notifications, call logs, etc.) are filtered out.
type Conversation struct {
	ID          string // full native thread ID
	ProductType string // "OneToOneChat" | "Chat" (group) | "Meeting" — from threadProperties.productThreadType
	Topic       string // from threadProperties.topic; "" for most 1:1 and some group chats
	LastMessage time.Time
	// MemberMRIs is the set of member MRIs extracted from the thread ID (1:1 chats)
	// or left empty for group chats. Format: "8:orgid:<guid>".
	// Callers use the idcache to resolve display names from MRIs.
	MemberMRIs []string
}

// rawConversationsResponse is the chatsvc /conversations envelope.
// Field name verified against live API: "conversations" array, "_metadata" object.
type rawConversationsResponse struct {
	Conversations []rawConversation `json:"conversations"`
	Metadata      struct {
		BackwardLink string `json:"backwardLink"`
		SyncState    string `json:"syncState"`
	} `json:"_metadata"`
}

// rawConversation is one entry in the chatsvc conversations list.
// The actual JSON uses "type": "Conversation" (not "threadtype") and encodes
// the chat-type discriminator inside threadProperties.threadType.
type rawConversation struct {
	ID               string `json:"id"`
	Type             string `json:"type"` // always "Conversation"
	ThreadProperties struct {
		ThreadType  string `json:"threadType"`        // "chat" | "meeting" | "space" | "topic" | "streamofnotifications" | …
		ProductType string `json:"productThreadType"` // "OneToOneChat" | "Chat" | …
		Topic       string `json:"topic"`
	} `json:"threadProperties"`
	LastMessage struct {
		// sequenceId is a millisecond timestamp in practice
		SequenceID json.Number `json:"sequenceId"`
	} `json:"lastMessage"`
}

// maxConvPages is the guardrail for the backwardLink follow loop
// (20 × 500 = 10000 conversations). Pages include channels and system
// streams, and long-tenured accounts carry thousands of meeting threads.
const maxConvPages = 20

// ListAllConversations performs a full scan of every chat and meeting chat
// (threadProperties.threadType "chat" or "meeting") the signed-in user
// participates in by following backwardLink pages. Channels and system
// streams are filtered out.
//
// Member display names are NOT resolved here — the chatsvc conversations list
// does not carry them. Callers that need display names should resolve MemberMRIs
// via the id cache or a separate Graph call.
func ListAllConversations(ctx context.Context, c *Client, profile string) ([]Conversation, error) {
	snap := NewSnapshotManager(profile, c)
	me, err := snap.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("get Plane A snapshot: %w", err)
	}
	region := me.Region
	if region == "" {
		region = defaultRegion
	}

	path := fmt.Sprintf(
		"/api/chatsvc/%s/v1/users/ME/conversations?view=msnp24Equivalent&pageSize=500",
		region,
	)

	const base = "https://teams.cloud.microsoft"

	var all []Conversation
	for i := 0; ; i++ {
		if i == maxConvPages {
			slog.Warn("conversation scan stopped at page limit; older chats are not searched", "pages", maxConvPages)
			break
		}
		raw, err := c.GetRaw(ctx, path)
		if err != nil {
			return all, fmt.Errorf("fetch conversations page %d: %w", i+1, err)
		}

		var page rawConversationsResponse
		if err := json.Unmarshal(raw, &page); err != nil {
			return all, fmt.Errorf("decode conversations page %d: %w", i+1, err)
		}

		for _, rc := range page.Conversations {
			if tt := rc.ThreadProperties.ThreadType; tt != "chat" && tt != "meeting" {
				continue
			}

			var lastMsg time.Time
			if seq := rc.LastMessage.SequenceID.String(); seq != "" && seq != "0" {
				// sequenceId is a Unix millisecond timestamp
				if ms, err := rc.LastMessage.SequenceID.Int64(); err == nil && ms > 0 {
					lastMsg = time.UnixMilli(ms)
				}
			}

			conv := Conversation{
				ID:          rc.ID,
				ProductType: rc.ThreadProperties.ProductType,
				Topic:       rc.ThreadProperties.Topic,
				LastMessage: lastMsg,
			}

			// For 1:1 chats the other user's orgid GUID is embedded in the
			// conversation ID: "19:<otherGuid>_<myGuid>@unq.gbl.spaces".
			// Extract both so callers can resolve display names from the cache.
			if rc.ThreadProperties.ProductType == "OneToOneChat" {
				conv.MemberMRIs = extractOneToOneMRIs(rc.ID)
			}

			all = append(all, conv)
		}

		backwardLink := page.Metadata.BackwardLink
		if backwardLink == "" {
			break
		}

		if strings.HasPrefix(backwardLink, base) {
			path = backwardLink[len(base):]
		} else {
			path = backwardLink
		}
	}

	return all, nil
}

// extractOneToOneMRIs parses a 1:1 conversation ID of the form
// "19:<guidA>_<guidB>@unq.gbl.spaces" and returns both as
// "8:orgid:<guid>" MRI strings. Returns nil if the ID doesn't match
// the expected pattern.
func extractOneToOneMRIs(id string) []string {
	// Strip leading "19:" and trailing "@unq.gbl.spaces" (or any @... suffix)
	s := id
	if strings.HasPrefix(s, "19:") {
		s = s[3:]
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		s = s[:at]
	}
	parts := strings.SplitN(s, "_", 2)
	if len(parts) != 2 {
		return nil
	}
	return []string{
		"8:orgid:" + parts[0],
		"8:orgid:" + parts[1],
	}
}
