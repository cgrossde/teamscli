package trouter

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/planea"
)

// Event is the normalised live event emitted by the Trouter client.
// Fields align with planea.NotificationItem where the concepts overlap.
// Live-only fields are documented with "live-only".
type Event struct {
	// Event is the human-readable verb (e.g. "sent a message").
	EventName string `json:"event"`

	// Type is the normalised event kind.
	// Values: message, mention, reply, reaction, call, edit, delete, presence, _reconnect
	Type string `json:"type"`

	// Subtype mirrors activity's subtype (e.g. "like", "missedCall", "started").
	Subtype string `json:"subtype"`

	// From is the display name of the actor.
	// Absent for type=presence of a third party.
	From string `json:"from,omitempty"`

	// FromMRI is the MRI of the actor.
	FromMRI string `json:"from_mri,omitempty"`

	// CreatedDateTime is the event timestamp in RFC 3339.
	CreatedDateTime string `json:"createdDateTime"`

	// IsRead is always false on live events (delivered before mark-read fires).
	IsRead *bool `json:"isRead,omitempty"`

	// Surface is "chat" or "channel". Absent when unknown.
	Surface string `json:"surface,omitempty"`

	// ChatID is the native chat ID when surface=chat.
	ChatID string `json:"chatId,omitempty"`

	// Ref is the short-form conversation ref (e.g. "chat:8d4f2e1a").
	Ref string `json:"ref,omitempty"`

	// SourceRef is the short-form message ref (e.g. "chat:8d4f2e1a:1700000000123").
	SourceRef string `json:"sourceRef,omitempty"`

	// Channel is present when surface=channel.
	Channel *ChannelRef `json:"channel,omitempty"`

	// ClientMessageId is the client-side message dedup ID. Live-only.
	ClientMessageId string `json:"clientMessageId,omitempty"`

	// Emoji is the Unicode glyph for reaction events. Live-only.
	Emoji string `json:"emoji,omitempty"`

	// Availability is the presence availability string. Live-only.
	Availability string `json:"availability,omitempty"`

	// Activity is the presence activity string. Live-only.
	Activity string `json:"activity,omitempty"`

	// MRI is the target MRI for presence events. Live-only.
	MRI string `json:"mri,omitempty"`

	// User is the UPN/email resolved from MRI for presence events. Live-only.
	User string `json:"user,omitempty"`
}

// ChannelRef matches the channel sub-object shape from activity.
type ChannelRef struct {
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
}

// boolPtr is a helper to get a pointer to a bool literal.
func boolPtr(b bool) *bool { return &b }

// ─── raw chatsvc wire types ───────────────────────────────────────────────────

// chatsvcEvent is the top-level message body from …/messaging.
// The shape mirrors the chatsvc event envelope used by purple-teams.
type chatsvcEvent struct {
	Type            string              `json:"type"`           // "EventMessage" for real events
	ID              string              `json:"id"`
	From            string              `json:"from"`           // URL ending in MRI
	IMDisplayName   string              `json:"imdisplayname"`
	Composetime     string              `json:"composetime"`
	MessageType     string              `json:"messagetype"`    // "Text", "RichText/Html", …
	ConversationLink string             `json:"conversationLink"` // thread URL
	SkypeEditedID   string              `json:"skypeeditedid"` // non-empty = edit
	SkypeDeletedID  string             `json:"skypedeletedid"` // non-empty = delete
	Properties      chatsvcProperties  `json:"properties"`
	Content         string             `json:"content"`
	ClientMessageID string             `json:"clientmessageid"`
}

type chatsvcProperties struct {
	Emotions string `json:"emotions"` // JSON array of emotion objects
}

// emotionEntry is one entry in the "emotions" JSON array.
type emotionEntry struct {
	Key     string          `json:"key"`     // "like", "heart", etc.
	Users   []emotionUser   `json:"users"`
}

type emotionUser struct {
	MRI         string `json:"mri"`
	DisplayName string `json:"displayName"`
}

// presenceEntry is one entry in the presence push array.
type presenceEntry struct {
	MRI          string `json:"mri"`
	Availability string `json:"availability"`
	Activity     string `json:"activity"`
}

// presenceBody is the top-level shape of a TeamsUnifiedPresenceService push.
type presenceBody struct {
	Presence []presenceEntry `json:"presence"`
}

// ─── parsers ─────────────────────────────────────────────────────────────────

// parseMessaging converts a decoded chatsvc event body into zero or more Events.
// Returns nil when the body should be ignored (non-EventMessage, system events, etc.).
func parseMessaging(body []byte, selfMRI string) ([]Event, error) {
	var evt chatsvcEvent
	if err := json.Unmarshal(body, &evt); err != nil {
		return nil, fmt.Errorf("trouter/events: unmarshal messaging: %w", err)
	}
	if evt.Type != "EventMessage" {
		return nil, nil
	}

	ts := parseComposetime(evt.Composetime)

	fromMRI := mriFromURL(evt.From)
	fromDisplay := evt.IMDisplayName

	threadID := threadIDFromConvLink(evt.ConversationLink)
	surface := planea.SurfaceFromThreadID(threadID)
	ref := planea.ShortThreadRef(threadID, surface)
	chatID := ""
	if surface == "chat" {
		chatID = threadID
	}

	// Build message ref (chat:8d4f:msgId or channel ref).
	sourceRef := ""
	if threadID != "" && evt.ID != "" {
		switch surface {
		case "chat":
			sourceRef = "chat:" + idcache.ShortID(threadID) + ":" + evt.ID
		case "channel":
			// For channel messages the ref needs team+channel; we emit what we have.
			sourceRef = ref + ":" + evt.ID
		}
	}

	result := []Event{}

	// ── Reaction ──────────────────────────────────────────────────────────────
	if evt.Properties.Emotions != "" {
		var emotions []emotionEntry
		if err := json.Unmarshal([]byte(evt.Properties.Emotions), &emotions); err == nil && len(emotions) > 0 {
			for _, em := range emotions {
				if len(em.Users) == 0 {
					continue
				}
				// Report the first/most recent reactor.
				u := em.Users[0]
				emoji := emojiFor(em.Key)
				ev := Event{
					EventName:       planea.EventName("reaction", em.Key),
					Type:            "reaction",
					Subtype:         em.Key,
					From:            u.DisplayName,
					FromMRI:         u.MRI,
					CreatedDateTime: ts,
					IsRead:          boolPtr(false),
					Surface:         surface,
					ChatID:          chatID,
					Ref:             ref,
					SourceRef:       sourceRef,
					ClientMessageId: evt.ClientMessageID,
					Emoji:           emoji,
				}
				if surface == "channel" {
					ev.Channel = &ChannelRef{Ref: ref}
					ev.ChatID = ""
				}
				result = append(result, ev)
			}
			return result, nil
		}
	}

	// ── Edit ──────────────────────────────────────────────────────────────────
	if evt.SkypeEditedID != "" {
		ev := Event{
			EventName:       planea.EventName("edit", ""),
			Type:            "edit",
			Subtype:         "",
			From:            fromDisplay,
			FromMRI:         fromMRI,
			CreatedDateTime: ts,
			IsRead:          boolPtr(false),
			Surface:         surface,
			ChatID:          chatID,
			Ref:             ref,
			SourceRef:       sourceRef,
			ClientMessageId: evt.ClientMessageID,
		}
		if surface == "channel" {
			ev.Channel = &ChannelRef{Ref: ref}
			ev.ChatID = ""
		}
		return []Event{ev}, nil
	}

	// ── Delete ────────────────────────────────────────────────────────────────
	if evt.SkypeDeletedID != "" {
		ev := Event{
			EventName:       planea.EventName("delete", ""),
			Type:            "delete",
			Subtype:         "",
			From:            fromDisplay,
			FromMRI:         fromMRI,
			CreatedDateTime: ts,
			IsRead:          boolPtr(false),
			Surface:         surface,
			ChatID:          chatID,
			Ref:             ref,
			SourceRef:       sourceRef,
		}
		if surface == "channel" {
			ev.Channel = &ChannelRef{Ref: ref}
			ev.ChatID = ""
		}
		return []Event{ev}, nil
	}

	// ── Message / Mention / Reply ──────────────────────────────────────────────
	typ := "message"
	// Mention: content contains an <at> tag that references the self MRI.
	if selfMRI != "" && strings.Contains(evt.Content, selfMRI) {
		typ = "mention"
	}
	// Reply: channel message with a parent message ID in the ID field means
	// it is a threaded reply. Trouter doesn't give us parentMessageId directly;
	// we use the presence of a non-zero skypereplyid or look at the message type.
	// For now we detect "reply" only if the messageType includes "/Reply".
	if strings.HasSuffix(evt.MessageType, "/Reply") {
		typ = "reply"
	}

	subtype := ""
	ev := Event{
		EventName:       planea.EventName(typ, subtype),
		Type:            typ,
		Subtype:         subtype,
		From:            fromDisplay,
		FromMRI:         fromMRI,
		CreatedDateTime: ts,
		IsRead:          boolPtr(false),
		Surface:         surface,
		ChatID:          chatID,
		Ref:             ref,
		SourceRef:       sourceRef,
		ClientMessageId: evt.ClientMessageID,
	}
	if surface == "channel" {
		ev.Channel = &ChannelRef{Ref: ref}
		ev.ChatID = ""
	}
	return []Event{ev}, nil
}

// parsePresence converts a presence push body into one Event per entry.
func parsePresence(body []byte) ([]Event, error) {
	var pb presenceBody
	if err := json.Unmarshal(body, &pb); err != nil {
		return nil, fmt.Errorf("trouter/events: unmarshal presence: %w", err)
	}
	ts := time.Now().UTC().Format(time.RFC3339)
	result := make([]Event, 0, len(pb.Presence))
	for _, p := range pb.Presence {
		ev := Event{
			EventName:       planea.EventName("presence", ""),
			Type:            "presence",
			Subtype:         "",
			CreatedDateTime: ts,
			MRI:             p.MRI,
			Availability:    p.Availability,
			Activity:        p.Activity,
		}
		result = append(result, ev)
	}
	return result, nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

// mriFromURL extracts the MRI from a Plane A contacts/users URL.
// E.g. "https://…/users/8:orgid:abc123" → "8:orgid:abc123".
func mriFromURL(u string) string {
	if idx := strings.LastIndex(u, "/"); idx >= 0 {
		candidate := u[idx+1:]
		// MRIs start with a digit followed by colon.
		if len(candidate) > 2 && candidate[1] == ':' {
			return candidate
		}
	}
	return u
}

// threadIDFromConvLink extracts the thread ID from a Trouter conversation link URL.
// E.g. "https://…/v1/users/…/conversations/19:xxx@thread.v2" → "19:xxx@thread.v2".
func threadIDFromConvLink(u string) string {
	if u == "" {
		return ""
	}
	// The thread ID is the last path segment.
	if idx := strings.LastIndex(u, "/"); idx >= 0 {
		return u[idx+1:]
	}
	return u
}

// parseComposetime parses the Teams composetime field.
// The format includes 7-digit fractional seconds, e.g. "2026-06-03T14:32:01.1234567Z".
func parseComposetime(s string) string {
	if s == "" {
		return time.Now().UTC().Format(time.RFC3339)
	}
	// Teams uses 7-digit sub-second precision; Go's time.RFC3339Nano handles up to 9.
	t, err := time.Parse("2006-01-02T15:04:05.9999999Z07:00", s)
	if err != nil {
		// Fallback: try plain RFC3339.
		t2, err2 := time.Parse(time.RFC3339, s)
		if err2 != nil {
			return s
		}
		return t2.UTC().Format(time.RFC3339)
	}
	return t.UTC().Format(time.RFC3339)
}

// emojiFor maps an emotion key to the corresponding Unicode emoji glyph.
func emojiFor(key string) string {
	switch key {
	case "like":
		return "👍"
	case "heart":
		return "❤️"
	case "laugh":
		return "😂"
	case "surprised":
		return "😮"
	case "sad":
		return "😢"
	case "angry":
		return "😠"
	default:
		return key
	}
}
