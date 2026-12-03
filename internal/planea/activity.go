package planea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/idcache"
)

// ErrCursorInvalid is returned when the server rejects the cursor token (HTTP 400).
// The caller should print a corrective message and suggest --full.
var ErrCursorInvalid = errors.New("activity cursor invalid or expired — run with --full to reset")

// ─── raw wire types (match the 48:notifications JSON exactly) ───────────────

type notificationsPage struct {
	Messages []rawNotification `json:"messages"`
	Metadata notifMetadata     `json:"_metadata"`
}

type notifMetadata struct {
	// syncState is a full URL used as a cursor for incremental polling.
	SyncState    string `json:"syncState"`
	BackwardLink string `json:"backwardLink"`
}

type rawNotification struct {
	ID              string             `json:"id"`
	Composetime     string             `json:"composetime"`
	Originalarrival string             `json:"originalarrivaltime"`
	From            string             `json:"from"` // full URL ending in MRI
	Imdisplayname   string             `json:"imdisplayname"`
	Properties      rawNotifProperties `json:"properties"`
}

type rawNotifProperties struct {
	// activity is present on live notifications; nil on deleted notifications.
	Activity *rawNotifActivity `json:"activity"`
	// deletetime > 0 means the notification was superseded/deleted.
	Deletetime int64 `json:"deletetime"`
	// isread is the server-authoritative read state.
	IsRead any `json:"isread"` // bool or absent; use parseBoolAny
}

type rawNotifActivity struct {
	ActivityType    string `json:"activityType"`
	ActivitySubtype string `json:"activitySubtype"`

	SourceThreadID    string `json:"sourceThreadId"`
	SourceMessageID   int64  `json:"sourceMessageId"`
	SourceUserId      string `json:"sourceUserId"`
	SourceUserDisplay string `json:"sourceUserImDisplayName"`
	MessagePreview    string `json:"messagePreview"`

	// customTapAction is a teams.microsoft.com deeplink for appCard items.
	CustomTapAction string `json:"customTapAction"`

	// activityContext is a generic bag; we only need ClumpTitle for display.
	ActivityContext rawActivityContext `json:"activityContext"`
}

type rawActivityContext struct {
	ClumpTitle string `json:"ClumpTitle"`
}

// ─── public output types ─────────────────────────────────────────────────────

// NotificationItem is the normalised, surface-independent record returned by
// GetNotifications. Fields that are inapplicable for a given item are zero.
type NotificationItem struct {
	// ID is the notification message ID (within 48:notifications).
	ID string
	// Timestamp is the notification arrival time.
	Timestamp time.Time
	// Type is our normalised activity type:
	//   mention, reply, reaction, call, appCard, message (fallback)
	Type string
	// Subtype is the raw server activitySubtype (e.g. "privateMeetingCreated",
	// "missedCall", "like"). Useful for finer-grained display in the cmd layer.
	Subtype string
	// Surface is "chat" or "channel".
	Surface string
	// FromMRI is the MRI of the actor (e.g. "8:orgid:<uuid>").
	FromMRI string
	// FromDisplay is the display name of the actor.
	FromDisplay string
	// SourceThreadID is the native ID of the source chat or channel.
	SourceThreadID string
	// SourceMessageID is the message ID within the source thread (0 when unknown).
	SourceMessageID int64
	// Preview is the message preview text.
	Preview string
	// IsRead is the server-authoritative read state.
	IsRead bool
	// AppName is the originating app display name (e.g. "Calendar Activity", "Reactions").
	AppName string
	// ActionURL is a teams.microsoft.com deeplink for calendar items (meeting details, etc.).
	// Empty for reaction, call, and message items.
	ActionURL string
	// CalendarEventID is the Graph-compatible event ID extracted from ActionURL, present
	// only when the embedded eventId uses the AAMk (EWS) format accepted by /me/events/{id}.
	CalendarEventID string
	// MeetingChatID is the meeting chat thread ID extracted from the ActionURL context
	// parameter (conversationId). Present for most calendar notifications where a
	// meeting chat exists. Use with: teamscli history chat:<MeetingChatID>
	MeetingChatID string
}

// NotificationsResult bundles the items and pagination state.
type NotificationsResult struct {
	Items []NotificationItem
	// NextCursor is the full syncState URL to pass on the next incremental call.
	// Empty string means the server returned no continuation.
	NextCursor string
}

// NotificationsOpts controls the GetNotifications query.
type NotificationsOpts struct {
	// Since filters to notifications at or after this time.
	// Used only when Cursor is empty (full scan).
	Since time.Time
	// Cursor is the opaque syncState URL from a previous call.
	// When non-empty and !Full, it is passed to the server for incremental fetch.
	Cursor string
	// Full ignores the cursor and re-scans from Since.
	Full bool
	// Types is an optional allowlist of normalised type strings.
	// An empty slice means all types are accepted.
	Types []string
	// PageSize controls the server-side page size (default 50).
	PageSize int
}

// GetNotifications fetches one page of notifications from 48:notifications.
//
// Cursor behaviour:
//   - When opts.Full is true or opts.Cursor is empty: omit cursor, pass startTime from Since.
//   - When opts.Cursor is non-empty and !Full: pass the cursor URL directly (server handles pagination).
//
// A HTTP 400 response from the cursor URL is mapped to ErrCursorInvalid.
func GetNotifications(ctx context.Context, c *Client, profile string, opts NotificationsOpts) (NotificationsResult, error) {
	snap := NewSnapshotManager(profile, c)
	me, err := snap.Get(ctx)
	if err != nil {
		return NotificationsResult{}, fmt.Errorf("get Plane A snapshot: %w", err)
	}
	region := me.Region
	if region == "" {
		region = defaultRegion
	}

	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	var path string
	if !opts.Full && opts.Cursor != "" {
		// The cursor is a full URL; strip the base.
		const base = "https://teams.cloud.microsoft"
		if strings.HasPrefix(opts.Cursor, base) {
			path = opts.Cursor[len(base):]
		} else {
			// Cursor from a different region or format — use as-is (DoRaw will build the full URL).
			path = opts.Cursor
		}
	} else {
		// Full scan: use startTime derived from Since.
		startMs := int64(0)
		if !opts.Since.IsZero() {
			startMs = opts.Since.UnixMilli()
		}
		path = fmt.Sprintf(
			"/api/chatsvc/%s/v1/users/ME/conversations/48:notifications/messages?startTime=%d&pageSize=%d",
			region, startMs, pageSize,
		)
	}

	raw, err := c.GetRaw(ctx, path)
	if err != nil {
		var he *HTTPError
		if errors.As(err, &he) && he.StatusCode == 400 {
			return NotificationsResult{}, ErrCursorInvalid
		}
		return NotificationsResult{}, fmt.Errorf("fetch 48:notifications: %w", err)
	}

	var page notificationsPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return NotificationsResult{}, fmt.Errorf("decode notifications page: %w", err)
	}

	typeSet := make(map[string]bool, len(opts.Types))
	for _, t := range opts.Types {
		typeSet[t] = true
	}

	items := make([]NotificationItem, 0, len(page.Messages))
	for _, n := range page.Messages {
		item, ok := parseNotification(n)
		if !ok {
			continue // deleted or unparseable
		}
		if len(typeSet) > 0 && !typeSet[item.Type] {
			continue // filtered out by --type
		}
		if !opts.Since.IsZero() && item.Timestamp.Before(opts.Since) {
			continue
		}
		items = append(items, item)
	}
	// The feed is ordered by arrival, not by when the event happened.
	sort.SliceStable(items, func(i, j int) bool { return items[i].Timestamp.After(items[j].Timestamp) })

	return NotificationsResult{
		Items:      items,
		NextCursor: page.Metadata.SyncState,
	}, nil
}

// parseNotification converts one raw notification into a NotificationItem.
// Returns (item, false) when the notification should be skipped.
func parseNotification(n rawNotification) (NotificationItem, bool) {
	// Skip deleted notifications.
	if n.Properties.Deletetime > 0 && n.Properties.Activity == nil {
		return NotificationItem{}, false
	}
	// Skip notifications without an activity blob.
	if n.Properties.Activity == nil {
		return NotificationItem{}, false
	}

	act := n.Properties.Activity

	ts, _ := parseNotifTime(n.Composetime)
	if ts.IsZero() {
		ts, _ = parseNotifTime(n.Originalarrival)
	}

	item := NotificationItem{
		ID:              n.ID,
		Timestamp:       ts,
		Type:            normaliseActivityType(act.ActivityType, act.ActivitySubtype),
		Subtype:         act.ActivitySubtype,
		FromMRI:         mriFromURL(n.From),
		FromDisplay:     act.SourceUserDisplay,
		SourceThreadID:  act.SourceThreadID,
		SourceMessageID: act.SourceMessageID,
		Preview:         act.MessagePreview,
		IsRead:          parseBoolAny(n.Properties.IsRead),
		AppName:         act.ActivityContext.ClumpTitle,
		ActionURL:       act.CustomTapAction,
		CalendarEventID: calendarEventIDFromTapURL(act.CustomTapAction),
		MeetingChatID:   meetingChatIDFromTapURL(act.CustomTapAction),
	}

	item.Surface = SurfaceFromThreadID(act.SourceThreadID)

	// When the source actor MRI is set and differs from the self-reference in From,
	// prefer it so FromMRI always reflects the actor not the self.
	if act.SourceUserId != "" && !strings.HasPrefix(act.SourceUserId, "28:app:") {
		item.FromMRI = act.SourceUserId
	}

	return item, true
}

// normaliseActivityType maps the raw activityType+subtype to our public type strings.
func normaliseActivityType(at, sub string) string {
	switch at {
	case "mention":
		return "mention"
	case "reply":
		return "reply"
	case "reactionInChat":
		return "reaction"
	case "call":
		return "call"
	case "msGraph":
		return "calendar"
	default:
		return "message"
	}
}

// EventName returns a human-readable description of what happened.
// Used verbatim in both plain-text and the JSON "event" field.
// Delegates to the shared EventName helper in eventnames.go.
func (n NotificationItem) EventName() string {
	return EventName(n.Type, n.Subtype)
}

// SurfaceFromThreadID determines whether a sourceThreadId refers to a channel
// or a chat by inspecting the thread ID suffix convention used by Teams.
//
//	"…@thread.tacv2"            → channel
//	"…@thread.skype"            → legacy channel
//	"…@unq.gbl.spaces"          → 1:1 or group DM chat
//	"19:meeting_…@thread.v2"    → meeting chat
//	anything else / empty       → "chat" (safe fallback)
func SurfaceFromThreadID(threadID string) string {
	if threadID == "" {
		return "chat"
	}
	lower := strings.ToLower(threadID)
	if strings.HasSuffix(lower, "@thread.tacv2") || strings.HasSuffix(lower, "@thread.skype") {
		return "channel"
	}
	return "chat"
}

// mriFromURL extracts the MRI from a Plane A contacts URL.
// E.g. "https://…/contacts/8:orgid:abc123" → "8:orgid:abc123".
func mriFromURL(u string) string {
	const marker = "/contacts/"
	idx := strings.LastIndex(u, marker)
	if idx < 0 {
		return u
	}
	return u[idx+len(marker):]
}

// parseBoolAny interprets any JSON value as bool.
// The server returns true/false (bool) or omits the field entirely.
func parseBoolAny(v any) bool {
	if v == nil {
		return false
	}
	switch b := v.(type) {
	case bool:
		return b
	case float64:
		return b != 0
	case string:
		return strings.EqualFold(b, "true") || b == "1"
	}
	return false
}

// parseNotifTime parses the Teams timestamp format which includes 7 decimal places.
// e.g. "2026-05-27T20:29:07.2150000Z"
func parseNotifTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, fmt.Errorf("empty")
	}
	// Try standard RFC3339 first.
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	// Teams uses 7-decimal-place fractional seconds.
	if t, err := time.Parse("2006-01-02T15:04:05.0000000Z", s); err == nil {
		return t, nil
	}
	// Fallback: strip trailing zeros beyond 9 digits.
	return time.Parse(time.RFC3339Nano, s)
}

// ShortThreadRef returns the idcache-style short reference string for a sourceThreadID.
// Surface determines the prefix: "channel" or "chat".
func ShortThreadRef(threadID, surface string) string {
	if threadID == "" {
		return ""
	}
	kind := idcache.KindChat
	if surface == "channel" {
		kind = idcache.KindChannel
	}
	return idcache.KindedShortID(kind, threadID)
}

// calendarEventIDFromTapURL extracts a Graph-compatible calendar event ID from a
// teams.microsoft.com/l/meeting/details/ deeplink.
//
// The URL carries an eventId query parameter. Only IDs starting with "AAMk"
// (EWS legacy format) are accepted — these can be used directly with
// GET /me/events/{id}. IDs starting with "AQMk" use a different encoding
// and cannot be used with the Graph calendar API without conversion.
func calendarEventIDFromTapURL(tapURL string) string {
	if tapURL == "" {
		return ""
	}
	u, err := url.Parse(tapURL)
	if err != nil {
		return ""
	}
	eventID := u.Query().Get("eventId")
	if strings.HasPrefix(eventID, "AAMk") {
		return eventID
	}
	return ""
}

// meetingChatIDFromTapURL extracts the meeting chat thread ID from the
// JSON-encoded "context" query parameter embedded in a Teams meeting deeplink.
// The context object contains "conversationId" which is the native chat thread
// ID for the meeting chat (e.g. "19:meeting_…@thread.v2").
// Returns "" when the URL cannot be parsed or conversationId is absent/null.
func meetingChatIDFromTapURL(tapURL string) string {
	if tapURL == "" {
		return ""
	}
	u, err := url.Parse(tapURL)
	if err != nil {
		return ""
	}
	raw := u.Query().Get("context")
	if raw == "" {
		return ""
	}
	var ctx struct {
		ConversationID *string `json:"conversationId"`
	}
	if err := json.Unmarshal([]byte(raw), &ctx); err != nil {
		return ""
	}
	if ctx.ConversationID == nil || *ctx.ConversationID == "" {
		return ""
	}
	return *ctx.ConversationID
}
