package graph

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ChatMessage is a single message in a chat or channel thread.
type ChatMessage struct {
	ID              string          `json:"id"`
	ReplyToID       string          `json:"replyToId,omitempty"`
	CreatedDateTime string          `json:"createdDateTime"`
	LastModified    string          `json:"lastModifiedDateTime,omitempty"`
	DeletedDateTime string          `json:"deletedDateTime,omitempty"`
	Body            MessageBody     `json:"body"`
	From            MessageFrom     `json:"from"`
	Reactions       []Reaction      `json:"reactions,omitempty"`
	Attachments     []Attachment    `json:"attachments,omitempty"`
	Mentions        []Mention       `json:"mentions,omitempty"`
	MessageType     string          `json:"messageType"`
	ReplyCount      int             `json:"replyCount,omitempty"`
	// EventDetail is present on system/event messages (messageType == "unknownFutureValue"
	// in Microsoft 365 tenants). The @odata.type discriminator identifies the event kind.
	EventDetail     json.RawMessage `json:"eventDetail,omitempty"`
}

// MessageBody holds the content type and content of a message.
type MessageBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

// MessageFrom identifies who sent a message.
type MessageFrom struct {
	User        *FromUser `json:"user,omitempty"`
	Application *FromApp  `json:"application,omitempty"`
}

// FromUser is a user identity on a message.
type FromUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	UserType    string `json:"userType,omitempty"`
}

// FromApp is an application identity on a message.
type FromApp struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Reaction is a single emoji reaction on a message.
type Reaction struct {
	ReactionType string `json:"reactionType"`
}

// Attachment is a file or card attached to a message.
type Attachment struct {
	ID          string `json:"id"`
	ContentType string `json:"contentType"`
	ContentURL  string `json:"contentUrl,omitempty"`
	Name        string `json:"name,omitempty"`
}

// MessageBlob is one identified blob in a message body or attachment list.
// Metadata only; bytes materialise via `read blob:<id>`.
type MessageBlob struct {
	Source string // "image" or "attachment"
	ID     string // 8-hex (no "blob:" prefix)
	URL    string
	Name   string // attachment.Name; "" for inline images
}

// Mention is an @-mention inside a message body.
type Mention struct {
	ID          int             `json:"id"`
	MentionText string          `json:"mentionText"`
	Mentioned   MentionedEntity `json:"mentioned"`
}

// MentionedEntity is the target of a Mention.
type MentionedEntity struct {
	User *FromUser `json:"user,omitempty"`
}

// SenderName returns the human-readable name of the message sender.
// For system event messages (from == null, eventDetail present) it synthesises
// a label from the @odata.type discriminator.
func SenderName(m ChatMessage) string {
	if m.From.User != nil && m.From.User.DisplayName != "" {
		return m.From.User.DisplayName
	}
	if m.From.Application != nil && m.From.Application.DisplayName != "" {
		return m.From.Application.DisplayName
	}
	if len(m.EventDetail) > 0 {
		return systemEventLabel(m.EventDetail)
	}
	return "(unknown)"
}

// IsSystemEvent reports whether the message is a system/lifecycle event
// (recording started, call ended, etc.) rather than a user message.
func IsSystemEvent(m ChatMessage) bool {
	// EventDetail is "null" (JSON null) on regular messages — json.RawMessage
	// will be the 4-byte literal `null`, which has len > 0 but is not a real
	// event detail. Only treat it as a system event when the value is a JSON
	// object (starts with '{').
	hasEventDetail := len(m.EventDetail) > 0 && m.EventDetail[0] == '{'
	return m.MessageType == "unknownFutureValue" || hasEventDetail
}

// SystemEventKind is the normalised event kind for a system message.
// The zero value (empty string) means the event should be filtered out.
type SystemEventKind string

const (
	EventKindFiltered          SystemEventKind = ""
	EventKindRecording         SystemEventKind = "recording"
	EventKindCallStarted       SystemEventKind = "callStarted"
	EventKindCallEnded         SystemEventKind = "callEnded"
	EventKindTranscriptAvail   SystemEventKind = "transcriptAvailable"
	EventKindMembersAdded      SystemEventKind = "membersAdded"
	EventKindMembersRemoved    SystemEventKind = "membersRemoved"
	EventKindChatRenamed       SystemEventKind = "chatRenamed"
	EventKindPolicyViolation   SystemEventKind = "policyViolation"
	EventKindAppEvent          SystemEventKind = "appEvent"
	EventKindUnknown           SystemEventKind = "systemEvent"
)

// Label returns the human-readable plain-text label for the kind.
// The camelCase string value (used in JSON) is kept separately as the constant value.
func (k SystemEventKind) Label() string {
	switch k {
	case EventKindRecording:
		return "recording"
	case EventKindCallStarted:
		return "call started"
	case EventKindCallEnded:
		return "call ended"
	case EventKindTranscriptAvail:
		return "transcript available"
	case EventKindMembersAdded:
		return "members added"
	case EventKindMembersRemoved:
		return "members removed"
	case EventKindChatRenamed:
		return "chat renamed"
	case EventKindPolicyViolation:
		return "policy violation"
	case EventKindAppEvent:
		return "app event"
	default:
		return "system event"
	}
}

// systemEventKind maps the raw @odata.type discriminator to a normalised
// SystemEventKind. Returns EventKindFiltered for events that should be
// silently dropped (e.g. internal meeting policy updates).
func systemEventKind(detail json.RawMessage) SystemEventKind {
	if len(detail) == 0 || detail[0] != '{' {
		return EventKindUnknown
	}
	var d struct {
		ODataType string `json:"@odata.type"`
	}
	if err := json.Unmarshal(detail, &d); err != nil {
		return EventKindUnknown
	}
	// Strip "#microsoft.graph." prefix if present.
	t := d.ODataType
	if after, ok := strings.CutPrefix(t, "#microsoft.graph."); ok {
		t = after
	}
	switch t {
	case "callRecordingEventMessageDetail":
		return EventKindRecording
	case "callStartedEventMessageDetail":
		return EventKindCallStarted
	case "callEndedEventMessageDetail":
		return EventKindCallEnded
	case "callTranscriptEventMessageDetail":
		return EventKindTranscriptAvail
	case "membersAddedEventMessageDetail",
		"membersJoinedEventMessageDetail": // alternate name used in some tenants
		return EventKindMembersAdded
	case "membersDeletedEventMessageDetail",
		"membersLeftEventMessageDetail": // alternate name
		return EventKindMembersRemoved
	case "chatRenamedEventMessageDetail":
		return EventKindChatRenamed
	case "meetingPolicyViolatedEventMessageDetail":
		return EventKindPolicyViolation
	case "teamsAppInstalledEventMessageDetail",
		"teamsAppRemovedEventMessageDetail":
		return EventKindAppEvent
	// Filtered: internal housekeeping events with no conversational value.
	case "meetingPolicyUpdatedEventMessageDetail",
		"channelAddedEventMessageDetail",
		"channelDeletedEventMessageDetail",
		"channelDescriptionUpdatedEventMessageDetail",
		"channelRenamedEventMessageDetail",
		"channelSetAsFavoriteByDefaultEventMessageDetail",
		"channelUnsetAsFavoriteByDefaultEventMessageDetail",
		"connectorAddedEventMessageDetail",
		"connectorRemovedEventMessageDetail",
		"connectorUpdatedEventMessageDetail",
		"tabUpdatedEventMessageDetail",
		"teamArchivedEventMessageDetail",
		"teamCreatedEventMessageDetail",
		"teamDeletedEventMessageDetail",
		"teamDescriptionUpdatedEventMessageDetail",
		"teamJoiningDisabledEventMessageDetail",
		"teamJoiningEnabledEventMessageDetail",
		"teamRenamedEventMessageDetail",
		"teamUnarchivedEventMessageDetail":
		return EventKindFiltered
	default:
		if t != "" {
			return EventKindUnknown
		}
		return EventKindUnknown
	}
}

// systemEventLabel returns the human-readable label for the event kind,
// suitable for use in plain-text output (e.g. "[call ended]").
func systemEventLabel(detail json.RawMessage) string {
	k := systemEventKind(detail)
	if k == EventKindFiltered {
		return ""
	}
	return "[" + k.Label() + "]"
}

// FormatMessageWithAttachmentBlobIDs formats a ChatMessage for plain-text output.
// containerRef is the chat or channel reference (e.g. "chat:ec6c3175") used in hints.
// attBlobIDs[i] is the blob ID for m.Attachments[i], or "" when not fetchable.
// Pass nil attBlobIDs for the original behaviour (no blob hints).
// Returns "" for system events that should be silently omitted from output.
//
// System events are handled specially:
//   - callRecordingEventMessageDetail/success → recording block with transcript hint
//   - callRecordingEventMessageDetail/chunkFinished → "" (intermediate, skip)
//   - policyViolation, unknown → "" (silently omitted)
//   - all other system events → compact one-liner "-- [type] ts --"
func FormatMessageWithAttachmentBlobIDs(m ChatMessage, containerRef string, attBlobIDs []string) string {
	// Timestamp: RFC3339 → "2006-01-02 15:04" local.
	ts := m.CreatedDateTime
	if t, err := time.Parse(time.RFC3339, m.CreatedDateTime); err == nil {
		ts = t.Local().Format("2006-01-02 15:04")
	}

	// System event branch.
	if IsSystemEvent(m) {
		return formatSystemEvent(m, ts, containerRef)
	}

	var b strings.Builder

	// Right anchor.
	label := "[ message ]=="
	if m.ReplyToID != "" {
		label = "[ reply   ]=="
	}

	// Left part: "== <author> <ts> "
	author := SenderName(m)
	const lineWidth = 120
	left := fmt.Sprintf("== %s %s ", author, ts)
	fill := lineWidth - len(left) - len(label)
	if fill < 1 {
		fill = 1
	}
	fmt.Fprintf(&b, "%s%s%s\n", left, strings.Repeat("=", fill), label)

	// Body
	body := m.Body.Content
	if m.Body.ContentType == "html" {
		body = HTMLToText(body)
	}
	if body != "" {
		fmt.Fprintf(&b, "%s\n", body)
	}

	// Reactions: aggregate by type, sort alphabetically.
	if len(m.Reactions) > 0 {
		counts := make(map[string]int, len(m.Reactions))
		for _, r := range m.Reactions {
			counts[r.ReactionType]++
		}
		types := make([]string, 0, len(counts))
		for t := range counts {
			types = append(types, t)
		}
		sort.Strings(types)
		segments := make([]string, len(types))
		for i, t := range types {
			segments[i] = fmt.Sprintf("%s ×%d", t, counts[t])
		}
		b.WriteString("  Reactions: " + strings.Join(segments, "  ") + "\n")
	}

	// Attachments
	for i, a := range m.Attachments {
		if a.Name == "" && a.ContentURL == "" {
			continue
		}
		var blobID string
		if attBlobIDs != nil && i < len(attBlobIDs) {
			blobID = attBlobIDs[i]
		}
		if a.ContentURL != "" {
			fmt.Fprintf(&b, "  [file] %s\n  → %s\n", a.Name, a.ContentURL)
		} else {
			fmt.Fprintf(&b, "  [file] %s\n", a.Name)
		}
		if blobID != "" {
			fmt.Fprintf(&b, "  → teamscli read blob:%s\n", blobID)
		}
	}

	// For channel messages, hint the read command — it expands the full reply thread.
	// For chat messages, the hint adds nothing; history already showed the content.
	if !strings.HasPrefix(containerRef, "chat:") {
		fmt.Fprintf(&b, "  → teamscli read %s:%s\n", containerRef, m.ID)
	}
	b.WriteByte('\n')
	return b.String()
}

// FormatMessage formats a ChatMessage for plain-text output.
// Wrapper around FormatMessageWithAttachmentBlobIDs with nil blob IDs.
func FormatMessage(m ChatMessage, containerRef string) string {
	return FormatMessageWithAttachmentBlobIDs(m, containerRef, nil)
}

// formatSystemEvent renders a system/lifecycle ChatMessage for plain-text output.
// Only recording events produce output; all other system events return "".
func formatSystemEvent(m ChatMessage, ts, containerRef string) string {
	kind := systemEventKind(m.EventDetail)

	switch kind {
	case EventKindFiltered, EventKindPolicyViolation, EventKindUnknown:
		// No conversational value — silently omit.
		return ""

	case EventKindRecording:
		var d callRecordingEventDetail
		if err := json.Unmarshal(m.EventDetail, &d); err != nil {
			return fmt.Sprintf("-- [recording] %s --\n\n", ts)
		}
		if d.CallRecordingStatus != "success" {
			return "" // intermediate chunk
		}
		var b strings.Builder
		dur := ""
		if d.CallRecordingDuration != "" {
			dur = " · " + fmtIsoDuration(d.CallRecordingDuration)
		}
		fmt.Fprintf(&b, "-- [recording] %s%s --\n", ts, dur)
		if d.CallRecordingName != "" {
			fmt.Fprintf(&b, "   %s\n", d.CallRecordingName)
		}
		if d.CallRecordingURL != "" {
			fmt.Fprintf(&b, "   %s\n", d.CallRecordingURL)
		}
		fmt.Fprintf(&b, "  → teamscli meetings transcript %s\n\n", containerRef)
		return b.String()

	default:
		// callStarted, callEnded, transcriptAvailable, membersAdded,
		// membersRemoved, chatRenamed, appEvent — compact one-liner.
		return fmt.Sprintf("-- [%s] %s --\n\n", kind.Label(), ts)
	}
}

// fmtIsoDuration formats an ISO 8601 duration (e.g. "PT52M13.572S") into a
// compact human-readable form (e.g. "52m13s"). Sub-second precision is dropped.
func fmtIsoDuration(iso string) string {
	s := iso
	if len(s) < 2 || s[:2] != "PT" {
		return iso
	}
	s = s[2:]
	var out, num strings.Builder
	for _, ch := range s {
		switch ch {
		case 'H', 'M', 'S':
			if num.Len() > 0 {
				n := num.String()
				// Drop fractional seconds: truncate at the decimal point.
				if ch == 'S' {
					if i := strings.IndexByte(n, '.'); i >= 0 {
						n = n[:i]
					}
				}
				if n != "0" && n != "" {
					out.WriteString(n)
					out.WriteRune(ch | 0x20) // to lower
				}
				num.Reset()
			}
		default:
			num.WriteRune(ch)
		}
	}
	if out.Len() == 0 {
		return iso
	}
	return out.String()
}

// MessageType returns the type string for a message, matching the JSON "type"
// field — used for the --type filter without allocating the full JSON map.
// Returns "" for messages that should be silently omitted (filtered system events).
func MessageType(m ChatMessage) string {
	if !IsSystemEvent(m) {
		return "message"
	}
	kind := systemEventKind(m.EventDetail)
	switch kind {
	case EventKindFiltered, EventKindPolicyViolation, EventKindUnknown:
		return ""
	case EventKindRecording:
		return "recording"
	default:
		return string(kind)
	}
}

// FormatMessageJSON returns a map suitable for JSON encoding of a message.
// blobs is the list of identified blobs for this message (may be nil).
// Returns nil for messages that should be omitted (non-recording system events,
// intermediate recording chunks).
func FormatMessageJSON(m ChatMessage, blobs []MessageBlob) map[string]any {
	// System event branch.
	if IsSystemEvent(m) {
		return formatSystemEventJSON(m)
	}

	body := m.Body.Content
	if m.Body.ContentType == "html" {
		body = HTMLToText(body)
	}

	out := map[string]any{
		"id":              m.ID,
		"type":            "message",
		"from":            SenderName(m),
		"createdDateTime": m.CreatedDateTime,
		"body":            body,
	}

	if m.ReplyToID != "" {
		out["replyToId"] = m.ReplyToID
	}

	if len(m.Attachments) > 0 {
		attachments := make([]map[string]any, 0, len(m.Attachments))
		for _, a := range m.Attachments {
			attachments = append(attachments, map[string]any{
				"id":          a.ID,
				"contentType": a.ContentType,
				"contentUrl":  a.ContentURL,
				"name":        a.Name,
			})
		}
		out["attachments"] = attachments
	}

	if len(m.Reactions) > 0 {
		reactions := make([]map[string]any, 0, len(m.Reactions))
		for _, r := range m.Reactions {
			reactions = append(reactions, map[string]any{
				"reactionType": r.ReactionType,
			})
		}
		out["reactions"] = reactions
	}

	if len(blobs) > 0 {
		encoded := make([]map[string]any, 0, len(blobs))
		for _, blob := range blobs {
			entry := map[string]any{
				"id":     "blob:" + blob.ID,
				"source": blob.Source,
				"url":    blob.URL,
			}
			if blob.Name != "" {
				entry["name"] = blob.Name
			}
			encoded = append(encoded, entry)
		}
		out["blobs"] = encoded
	}

	return out
}

// formatSystemEventJSON encodes a system event message as a JSON map.
// Returns nil for all system events except recordings.
func formatSystemEventJSON(m ChatMessage) map[string]any {
	kind := systemEventKind(m.EventDetail)

	switch kind {
	case EventKindFiltered, EventKindPolicyViolation, EventKindUnknown:
		return nil

	case EventKindRecording:
		var d callRecordingEventDetail
		if err := json.Unmarshal(m.EventDetail, &d); err == nil {
			if d.CallRecordingStatus != "success" {
				return nil // intermediate chunk
			}
			return map[string]any{
				"id":                m.ID,
				"type":              "recording",
				"createdDateTime":   m.CreatedDateTime,
				"recordingName":     d.CallRecordingName,
				"recordingUrl":      d.CallRecordingURL,
				"recordingDuration": fmtIsoDuration(d.CallRecordingDuration),
			}
		}
		return nil

	default:
		// callStarted, callEnded, transcriptAvailable, membersAdded,
		// membersRemoved, chatRenamed, appEvent — kind string is the type.
		return map[string]any{
			"id":              m.ID,
			"type":            string(kind),
			"createdDateTime": m.CreatedDateTime,
		}
	}
}

