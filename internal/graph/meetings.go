package graph

// meetings.go — VTT transcript utilities.
//
// The /me/onlineMeetings Graph endpoints (GetOnlineMeeting, ListOnlineMeetings,
// transcripts, recordings) require OnlineMeetings.Read / OnlineMeetingTranscript.Read.All
// which are admin-consent-gated in the Microsoft 365 tenant. Those functions have been removed.
//
// Meetings are accessible via the calendar API — use ListCalendarEvents with
// CalendarEvent.IsOnlineMeeting filtering (see cmd/meetings.go).
//
// ParseVTTToText and IsVTT are kept here for use when Plane A transcript fetch
// is implemented.

import (
	"bytes"
	"strings"
)

// ParseVTTToText converts a WebVTT transcript to plain text with speaker labels.
// VTT format:
//
//	WEBVTT
//
//	00:00:01.000 --> 00:00:05.000
//	<v Speaker Name>Text spoken by speaker</v>
func ParseVTTToText(vtt []byte) string {
	lines := strings.Split(string(vtt), "\n")
	var out strings.Builder
	lastSpeaker := ""

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		// Skip header, timestamps, numeric cue IDs, NOTE lines, and blanks.
		if trimmed == "" || trimmed == "WEBVTT" || strings.Contains(trimmed, "-->") {
			continue
		}
		if strings.HasPrefix(trimmed, "NOTE") {
			continue
		}
		// Match <v Speaker>text</v>
		if idx := strings.Index(trimmed, "<v "); idx == 0 {
			end := strings.Index(trimmed, ">")
			if end < 0 {
				continue
			}
			speaker := trimmed[3:end]
			text := trimmed[end+1:]
			if ci := strings.Index(text, "</v>"); ci >= 0 {
				text = text[:ci]
			}
			// Strip any remaining tags.
			text = stripTags(text)
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if speaker != lastSpeaker {
				if out.Len() > 0 {
					out.WriteByte('\n')
				}
				out.WriteString(speaker)
				out.WriteString(": ")
				lastSpeaker = speaker
			} else {
				out.WriteByte(' ')
			}
			out.WriteString(text)
			continue
		}
		// Plain text line (no speaker tag).
		clean := stripTags(trimmed)
		if clean != "" {
			out.WriteByte(' ')
			out.WriteString(clean)
		}
	}
	return strings.TrimSpace(out.String())
}

// stripTags removes HTML tags from a string (used for VTT cue content).
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// IsVTT reports whether content looks like a WebVTT file.
func IsVTT(content []byte) bool {
	return bytes.HasPrefix(content, []byte("WEBVTT"))
}
