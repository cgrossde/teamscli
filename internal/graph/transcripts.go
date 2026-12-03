package graph

// transcripts.go — Graph-native meeting transcript access.
//
// These functions use the delegated Microsoft Graph transcript API:
//
//	GET /me/onlineMeetings?$filter=JoinWebUrl eq '<double-encoded join URL>'
//	GET /me/onlineMeetings/{meetingId}/transcripts?$select=id,createdDateTime
//	GET /me/onlineMeetings/{meetingId}/transcripts/{id}/content?$format=text/vtt
//
// They require OnlineMeetings.Read and OnlineMeetingTranscript.Read.All.
// Those scopes are intentionally not part of the compiled-in defaults; see
// OAuthConfigFromEnv in auth.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Transcript is one callTranscript metadata record returned by Graph.
type Transcript struct {
	ID              string `json:"id"`
	MeetingID       string `json:"meetingId,omitempty"`
	CreatedDateTime string `json:"createdDateTime"`
}

var (
	// ErrOnlineMeetingNotFound is returned when a join URL resolves to no
	// online meeting.
	ErrOnlineMeetingNotFound = errors.New("online meeting not found for join URL")

	// ErrNoTranscripts is returned when a meeting has no transcript records.
	ErrNoTranscripts = errors.New("no transcripts found for this meeting")
)

// ResolveOnlineMeetingID maps a Teams join URL to its opaque online meeting ID.
//
// Graph matches JoinWebUrl through an OData filter that is encoding-sensitive.
// The Python reference client documents the required transform: decode the
// calendar URL, percent-encode it with an empty safe set, build the filter
// expression, then percent-encode the whole expression again while leaving
// '=' and '\” unescaped.
func ResolveOnlineMeetingID(ctx context.Context, c *Client, joinURL string) (string, error) {
	if strings.TrimSpace(joinURL) == "" {
		return "", fmt.Errorf("resolve online meeting: empty join URL")
	}

	path := "/me/onlineMeetings?$filter=" + JoinWebURLFilter(joinURL)
	raw, err := c.GetAll(ctx, path)
	if err != nil {
		return "", fmt.Errorf("resolve online meeting: %w", err)
	}

	for _, item := range raw {
		var meeting struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &meeting); err != nil {
			return "", fmt.Errorf("decode online meeting: %w", err)
		}
		if meeting.ID != "" {
			return meeting.ID, nil
		}
	}
	return "", ErrOnlineMeetingNotFound
}

// JoinWebURLFilter builds the OData $filter value for a JoinWebUrl lookup.
// It is exported so the encoding contract can be tested directly.
func JoinWebURLFilter(joinURL string) string {
	// Python's urllib.parse.unquote does not treat '+' as a space; Go's
	// PathUnescape has the same semantics (QueryUnescape does not).
	decoded, err := url.PathUnescape(joinURL)
	if err != nil {
		decoded = joinURL
	}
	encodedJoinURL := percentEncode(decoded, "")
	filter := "JoinWebUrl eq '" + encodedJoinURL + "'"
	return percentEncode(filter, "='")
}

// percentEncode percent-encodes s, leaving RFC 3986 unreserved characters and
// every byte in safe untouched. It mirrors Python's urllib.parse.quote.
func percentEncode(s, safe string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if isUnreserved(ch) || strings.IndexByte(safe, ch) >= 0 {
			b.WriteByte(ch)
			continue
		}
		const hex = "0123456789ABCDEF"
		b.WriteByte('%')
		b.WriteByte(hex[ch>>4])
		b.WriteByte(hex[ch&0x0f])
	}
	return b.String()
}

func isUnreserved(ch byte) bool {
	switch {
	case ch >= 'a' && ch <= 'z':
		return true
	case ch >= 'A' && ch <= 'Z':
		return true
	case ch >= '0' && ch <= '9':
		return true
	}
	switch ch {
	case '-', '.', '_', '~':
		return true
	}
	return false
}

// ListMeetingTranscripts lists the transcripts attached to an online meeting.
func ListMeetingTranscripts(ctx context.Context, c *Client, meetingID string) ([]Transcript, error) {
	if strings.TrimSpace(meetingID) == "" {
		return nil, fmt.Errorf("list transcripts: empty meeting ID")
	}

	path := fmt.Sprintf(
		"/me/onlineMeetings/%s/transcripts?$select=id,createdDateTime",
		url.PathEscape(meetingID),
	)
	raw, err := c.GetAll(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("list transcripts: %w", err)
	}

	transcripts := make([]Transcript, 0, len(raw))
	for _, item := range raw {
		var t Transcript
		if err := json.Unmarshal(item, &t); err != nil {
			return nil, fmt.Errorf("decode transcript metadata: %w", err)
		}
		if t.ID == "" {
			continue
		}
		t.MeetingID = meetingID
		transcripts = append(transcripts, t)
	}
	if len(transcripts) == 0 {
		return nil, ErrNoTranscripts
	}
	return transcripts, nil
}

// GetTranscriptVTT downloads the speaker-attributed WebVTT content for one
// transcript. When the tenant disables speaker attribution, Graph answers
// text/vtt with 403 SpeakerAttributionNotAllowed; the function retries once
// with the unattributed representation.
func GetTranscriptVTT(ctx context.Context, c *Client, meetingID, transcriptID string) ([]byte, error) {
	if strings.TrimSpace(meetingID) == "" || strings.TrimSpace(transcriptID) == "" {
		return nil, fmt.Errorf("get transcript: meeting ID and transcript ID are required")
	}

	base := fmt.Sprintf(
		"/me/onlineMeetings/%s/transcripts/%s/content",
		url.PathEscape(meetingID),
		url.PathEscape(transcriptID),
	)

	content, err := c.GetRaw(ctx, base+"?$format=text/vtt")
	if err != nil {
		var httpErr *HTTPError
		if errors.As(err, &httpErr) &&
			httpErr.StatusCode == 403 &&
			httpErr.InnerErrorCode == "SpeakerAttributionNotAllowed" {
			content, err = c.GetRawWithAccept(ctx, base, "application/vnd.microsoft.graph.transcript+text")
		}
		if err != nil {
			return nil, fmt.Errorf("get transcript content: %w", err)
		}
	}

	content = bytes.TrimPrefix(content, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(content)) == 0 {
		return nil, fmt.Errorf("get transcript content: empty response")
	}
	if !IsVTT(content) {
		return nil, fmt.Errorf("get transcript content: unexpected response (not WebVTT)")
	}
	return content, nil
}
