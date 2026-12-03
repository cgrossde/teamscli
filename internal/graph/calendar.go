package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// DateTimeTimeZone is the Graph API representation of a date+time with timezone.
type DateTimeTimeZone struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

// OnlineMeetingInfo holds the join URL for an online meeting attached to a calendar event.
type OnlineMeetingInfo struct {
	JoinURL string `json:"joinUrl,omitempty"`
}

// EmailAddress holds a display name and SMTP address.
type EmailAddress struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Recipient wraps an EmailAddress as used in organizer/recipient fields.
type Recipient struct {
	EmailAddress EmailAddress `json:"emailAddress"`
}

// AttendeeStatus describes an attendee's response to a meeting invite.
type AttendeeStatus struct {
	Response string `json:"response"`
	Time     string `json:"time,omitempty"`
}

// Attendee is a calendar event attendee with their RSVP status.
type Attendee struct {
	EmailAddress EmailAddress   `json:"emailAddress"`
	Status       AttendeeStatus `json:"status"`
	Type         string         `json:"type"`
}

// Location holds the display name of a meeting location.
type Location struct {
	DisplayName string `json:"displayName,omitempty"`
}

// CalendarEvent represents an Outlook calendar event from the Graph API.
type CalendarEvent struct {
	ID               string             `json:"id"`
	Subject          string             `json:"subject"`
	BodyPreview      string             `json:"bodyPreview,omitempty"`
	Body             *MessageBody       `json:"body,omitempty"`
	Start            DateTimeTimeZone   `json:"start"`
	End              DateTimeTimeZone   `json:"end"`
	IsAllDay         bool               `json:"isAllDay"`
	IsCancelled      bool               `json:"isCancelled"`
	IsOnlineMeeting  bool               `json:"isOnlineMeeting"`
	OnlineMeetingURL string             `json:"onlineMeetingUrl,omitempty"`
	OnlineMeeting    *OnlineMeetingInfo `json:"onlineMeeting,omitempty"`
	Organizer        Recipient          `json:"organizer"`
	Attendees        []Attendee         `json:"attendees,omitempty"`
	Location         *Location          `json:"location,omitempty"`
	ResponseStatus   AttendeeStatus     `json:"responseStatus"`
	ShowAs           string             `json:"showAs,omitempty"`
	WebLink          string             `json:"webLink,omitempty"`
}

// MyResponseLabel returns a short human-readable label for the signed-in
// user's RSVP status on a calendar event.
//
// Graph values: "accepted", "tentativelyAccepted", "declined",
// "notResponded", "organizer", "none".
func MyResponseLabel(e CalendarEvent) string {
	switch e.ResponseStatus.Response {
	case "accepted":
		return "accepted"
	case "tentativelyAccepted":
		return "tentative"
	case "declined":
		return "declined"
	case "organizer":
		return "organizer"
	case "notResponded", "none", "":
		return "not responded"
	default:
		return e.ResponseStatus.Response
	}
}

// MeetingChatID extracts the Teams chat thread ID from a meetup-join URL.
// The URL path is of the form /l/meetup-join/<encoded-threadId>/0?...
// Returns "" if the URL cannot be parsed or does not match the expected form.
func MeetingChatID(joinURL string) string {
	u, err := url.Parse(joinURL)
	if err != nil {
		return ""
	}
	// Path: /l/meetup-join/19%3ameeting_...%40thread.v2/0
	parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 5)
	// parts: ["l", "meetup-join", "<encoded>", "0", ...]
	if len(parts) < 4 || parts[0] != "l" || parts[1] != "meetup-join" {
		return ""
	}
	threadID, err := url.PathUnescape(parts[2])
	if err != nil {
		return ""
	}
	if !strings.Contains(threadID, "@thread") {
		return ""
	}
	return threadID
}

// ListCalendarEvents returns calendar events in the given time window.
//
// Zero-value start defaults to today midnight (local time); zero-value end
// defaults to start + 7 days. A limit ≤ 0 defaults to 50.
func ListCalendarEvents(ctx context.Context, c *Client, start, end time.Time, limit int) ([]CalendarEvent, error) {
	if start.IsZero() {
		now := time.Now()
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}
	if end.IsZero() {
		end = start.Add(7 * 24 * time.Hour)
	}
	if limit <= 0 {
		limit = 50
	}

	path := fmt.Sprintf(
		"/me/calendarView?startDateTime=%s&endDateTime=%s&$top=%d&$orderby=start/dateTime",
		start.UTC().Format(time.RFC3339),
		end.UTC().Format(time.RFC3339),
		limit,
	)

	raw, err := c.GetAll(ctx, path)
	if err != nil {
		return nil, err
	}

	events := make([]CalendarEvent, 0, len(raw))
	for _, item := range raw {
		var e CalendarEvent
		if err := json.Unmarshal(item, &e); err != nil {
			return nil, fmt.Errorf("calendar event decode: %w", err)
		}
		events = append(events, e)
	}
	return events, nil
}

// GetCalendarEvent fetches a single calendar event by ID.
func GetCalendarEvent(ctx context.Context, c *Client, eventID string) (CalendarEvent, error) {
	const fields = "id,subject,body,start,end,isAllDay,isCancelled,isOnlineMeeting,onlineMeetingUrl,onlineMeeting,organizer,attendees,location,responseStatus,showAs,webLink"
	path := fmt.Sprintf("/me/events/%s?$select=%s", eventID, fields)

	var e CalendarEvent
	if err := c.Get(ctx, path, &e); err != nil {
		return CalendarEvent{}, err
	}
	return e, nil
}

// graphDateTimeLayout is the format used by Graph API dateTime fields.
// Fractional seconds vary (up to 7 digits), so we try with and without them.
const graphDateTimeLayout = "2006-01-02T15:04:05.0000000"
const graphDateTimeLayoutShort = "2006-01-02T15:04:05"

// EventStartTime parses the start time of a calendar event into a time.Time.
//
// The DateTimeTimeZone.DateTime field is a local wall-clock time string
// (e.g. "2026-05-20T09:00:00.0000000") in the named timezone. If TimeZone is
// set and loadable, the result is in that location; otherwise UTC is assumed.
func EventStartTime(e CalendarEvent) time.Time {
	return parseDateTimeTimeZone(e.Start)
}

// EventEndTime parses the end time of a calendar event into a time.Time.
func EventEndTime(e CalendarEvent) time.Time {
	return parseDateTimeTimeZone(e.End)
}

func parseDateTimeTimeZone(dt DateTimeTimeZone) time.Time {
	loc := time.UTC
	if dt.TimeZone != "" && dt.TimeZone != "UTC" {
		if l, err := time.LoadLocation(dt.TimeZone); err == nil {
			loc = l
		}
	}

	// Try full fractional-second layout first, then short.
	if t, err := time.ParseInLocation(graphDateTimeLayout, dt.DateTime, loc); err == nil {
		return t
	}
	if t, err := time.ParseInLocation(graphDateTimeLayoutShort, dt.DateTime, loc); err == nil {
		return t
	}
	return time.Time{}
}
