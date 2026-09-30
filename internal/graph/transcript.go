package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// RecordingInfo describes a completed meeting recording found in a meeting chat.
type RecordingInfo struct {
	RecordingURL string // SharePoint stream.aspx URL
	MeetingEnd   time.Time
	Topic        string
}

// MeetingRecording describes one recording event found in a meeting chat.
type MeetingRecording struct {
	URL         string    // SharePoint stream.aspx URL
	DisplayName string    // e.g. "Meeting Recording"
	Duration    string    // ISO 8601 duration e.g. "PT52M13S", empty if not present
	CreatedAt   time.Time // timestamp of the recording-complete event
}

// callRecordingEventDetail is the eventDetail shape for recording-complete system messages.
type callRecordingEventDetail struct {
	ODataType             string `json:"@odata.type"`
	CallRecordingStatus   string `json:"callRecordingStatus"`
	CallRecordingURL      string `json:"callRecordingUrl"`
	CallRecordingName     string `json:"callRecordingDisplayName"`
	CallRecordingDuration string `json:"callRecordingDuration"` // ISO 8601 duration e.g. "PT52M13S"
}

// callEndedEventDetail is the eventDetail shape for call-ended system messages.
type callEndedEventDetail struct {
	ODataType string `json:"@odata.type"`
}

// systemMessage is the minimal shape we need from chat messages when looking
// for recording / call-ended event details.
type systemMessage struct {
	ID              string          `json:"id"`
	MessageType     string          `json:"messageType"`
	CreatedDateTime string          `json:"createdDateTime"`
	EventDetail     json.RawMessage `json:"eventDetail"`
}

// FindMeetingRecordingURL scans a meeting chat for the most recent successful
// recording event and returns the SharePoint recording URL plus the meeting
// end time. Returns an error wrapping ErrNoRecording when no recording is found.
//
// Only `Chat.ReadWrite` is required — no `OnlineMeetings.Read` admin consent.
func FindMeetingRecordingURL(ctx context.Context, c *Client, chatID string) (RecordingInfo, error) {
	// Fetch the most recent messages (newest first); recordings typically appear
	// within minutes of the meeting ending, so the first page is sufficient.
	page, err := c.GetPage(ctx, fmt.Sprintf(
		"/me/chats/%s/messages?$top=50", chatID,
	))
	if err != nil {
		return RecordingInfo{}, fmt.Errorf("fetching chat messages: %w", err)
	}

	var msgs []systemMessage
	if err := json.Unmarshal(page.Value, &msgs); err != nil {
		return RecordingInfo{}, fmt.Errorf("decoding messages: %w", err)
	}

	var info RecordingInfo

	for _, m := range msgs {
		// Recording/call events arrive as either "systemEventMessage" or
		// "unknownFutureValue" depending on Graph API version and tenant config.
		// Accept both; the actual event type is discriminated by @odata.type in eventDetail.
		if (m.MessageType != "systemEventMessage" && m.MessageType != "unknownFutureValue") || len(m.EventDetail) == 0 {
			continue
		}

		// Decode just enough to check the type.
		var typed struct {
			ODataType string `json:"@odata.type"`
		}
		if err := json.Unmarshal(m.EventDetail, &typed); err != nil {
			continue
		}

		switch {
		case strings.HasSuffix(typed.ODataType, "callRecordingEventMessageDetail"):
			var d callRecordingEventDetail
			if err := json.Unmarshal(m.EventDetail, &d); err != nil {
				continue
			}
			if d.CallRecordingStatus != "success" || d.CallRecordingURL == "" {
				continue
			}
			// Prefer a SharePoint URL (usable via browser session) over a Graph
			// hosted-content URL (requires a Bearer token, unusable in the browser
			// scrape path). Keep scanning if we only have a Graph URL so far.
			isGraph := strings.HasPrefix(d.CallRecordingURL, "https://graph.microsoft.com")
			if info.RecordingURL == "" || !isGraph {
				info.RecordingURL = d.CallRecordingURL
			}

		case strings.HasSuffix(typed.ODataType, "callEndedEventMessageDetail"):
			if t, err := time.Parse(time.RFC3339, m.CreatedDateTime); err == nil {
				info.MeetingEnd = t
			}
		}

		// Stop once we have a SharePoint URL and a meeting-end time.
		isGraphURL := strings.HasPrefix(info.RecordingURL, "https://graph.microsoft.com")
		if info.RecordingURL != "" && !isGraphURL && !info.MeetingEnd.IsZero() {
			break
		}
	}

	if info.RecordingURL == "" {
		return RecordingInfo{}, ErrNoRecording
	}

	// Fetch chat topic for context.
	ch, err := GetChat(ctx, c, chatID)
	if err == nil {
		info.Topic = ch.Topic
	}

	return info, nil
}

// ErrNoRecording is returned when no completed recording event is found in a
// meeting chat.
var ErrNoRecording = fmt.Errorf("no completed recording found in this meeting chat")

// FindAllMeetingRecordings scans a meeting chat for all successful recording events
// and returns them in reverse-chronological order (newest first).
// Returns ErrNoRecording when no recordings are found.
// Only Chat.ReadWrite is required — no OnlineMeetings.Read admin consent.
func FindAllMeetingRecordings(ctx context.Context, c *Client, chatID string) ([]MeetingRecording, error) {
	page, err := c.GetPage(ctx, fmt.Sprintf(
		"/me/chats/%s/messages?$orderby=createdDateTime+desc&$top=50", chatID,
	))
	if err != nil {
		return nil, fmt.Errorf("fetching chat messages: %w", err)
	}

	var allMsgs []systemMessage
	if err := json.Unmarshal(page.Value, &allMsgs); err != nil {
		return nil, fmt.Errorf("decoding messages: %w", err)
	}

	// Follow pages — a meeting may have multiple recordings spread across history.
	// Cap at 20 pages (same safety limit as GetAll).
	next := page.NextLink
	for i := 0; i < 19 && next != ""; i++ {
		p, err := c.GetPage(ctx, next)
		if err != nil {
			break
		}
		var batch []systemMessage
		if err := json.Unmarshal(p.Value, &batch); err != nil {
			break
		}
		allMsgs = append(allMsgs, batch...)
		next = p.NextLink
	}

	var recordings []MeetingRecording
	for _, m := range allMsgs {
		if (m.MessageType != "systemEventMessage" && m.MessageType != "unknownFutureValue") || len(m.EventDetail) == 0 {
			continue
		}
		var typed struct {
			ODataType string `json:"@odata.type"`
		}
		if err := json.Unmarshal(m.EventDetail, &typed); err != nil {
			continue
		}
		if !strings.HasSuffix(typed.ODataType, "callRecordingEventMessageDetail") {
			continue
		}
		var d callRecordingEventDetail
		if err := json.Unmarshal(m.EventDetail, &d); err != nil {
			continue
		}
		if d.CallRecordingStatus != "success" || d.CallRecordingURL == "" {
			continue
		}
		rec := MeetingRecording{
			URL:         d.CallRecordingURL,
			DisplayName: d.CallRecordingName,
			Duration:    d.CallRecordingDuration,
		}
		if t, err := time.Parse(time.RFC3339, m.CreatedDateTime); err == nil {
			rec.CreatedAt = t
		}
		recordings = append(recordings, rec)
	}

	if len(recordings) == 0 {
		return nil, ErrNoRecording
	}
	return recordings, nil
}
