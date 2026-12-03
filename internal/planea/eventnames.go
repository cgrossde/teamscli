package planea

import (
	"strings"
	"unicode"
)

// eventNames maps (type, subtype) → human-readable event name.
// Single source of truth for both activity notifications and live Trouter events.
// Both plain-text output and the JSON "event" field use these strings verbatim.
// Sorted by type, then subtype.
var eventNames = map[[2]string]string{
	// calendar — msGraph notifications (activity only)
	{"calendar", "delegateMeetingCreated"}:  "created a delegated meeting",
	{"calendar", "delegateMeetingUpdated"}:  "updated a delegated meeting",
	{"calendar", "privateMeetingCanceled"}:  "cancelled a meeting",
	{"calendar", "privateMeetingCreated"}:   "invited you to a meeting",
	{"calendar", "privateMeetingForwarded"}: "forwarded a meeting invite",
	{"calendar", "privateMeetingUpdated"}:   "updated a meeting",
	// call
	{"call", "ended"}:      "ended a call",
	{"call", "missedCall"}: "missed call",
	{"call", "started"}:    "started a call",
	// reaction
	{"reaction", "angry"}:     "reacted 😠",
	{"reaction", "heart"}:     "reacted ❤️",
	{"reaction", "laugh"}:     "reacted 😂",
	{"reaction", "like"}:      "reacted 👍",
	{"reaction", "sad"}:       "reacted 😢",
	{"reaction", "surprised"}: "reacted 😮",
	// conversation (activity + live)
	{"mention", ""}: "mentioned you",
	{"reply", ""}:   "replied",
	{"message", ""}: "sent a message",
	// live-only
	{"edit", ""}:     "edited message",
	{"delete", ""}:   "deleted message",
	{"presence", ""}: "presence changed",
}

// EventName returns a human-readable description of the (type, subtype) pair.
// Used verbatim in both plain-text output and the JSON "event" field.
// Falls back gracefully for unknown subtypes.
func EventName(typ, subtype string) string {
	if name, ok := eventNames[[2]string{typ, subtype}]; ok {
		return name
	}
	switch typ {
	case "reaction":
		if subtype != "" {
			return "reacted " + subtype
		}
		return "reacted"
	case "calendar":
		if subtype != "" {
			return "calendar: " + splitCamel(subtype)
		}
		return "calendar notification"
	case "call":
		if subtype != "" {
			return subtype
		}
		return "call"
	case "mention":
		return "mentioned you"
	case "reply":
		return "replied"
	case "edit":
		return "edited message"
	case "delete":
		return "deleted message"
	case "presence":
		return "presence changed"
	default:
		return "sent a message"
	}
}

// splitCamel renders an unmapped camelCase subtype as lower-case words:
// "privateMeetingRescheduled" → "private meeting rescheduled".
func splitCamel(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte(' ')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
