// Package trouter implements the Teams Trouter WebSocket client.
// Trouter is the Teams internal push infrastructure that delivers real-time
// events (messages, edits, deletes, reactions, presence, calls) over a
// Socket.IO-v0 connection.
//
// Protocol reference: purple-teams teams_trouter.c (665 lines)
package trouter

import (
	"fmt"
	"strconv"
	"strings"
)

// Frame types (Socket.IO-v0 message type codes).
const (
	frameConnect    = "1" // "1::" — connection acknowledged
	frameHeartbeat  = "2" // "2::" — heartbeat (not used for ping; we use 5:::{"name":"ping"})
	frameMessage    = "3" // "3:::{json}" — ephemeral server push; must be acked
	frameJSON       = "4" // "4:::{json}" — JSON message (unused by Trouter)
	frameEvent      = "5" // "5:N+::{json}" — named event from us to server
	frameAck        = "6" // "6:::N" — ack from server for our numbered event
	frameError      = "7" // "7:::<error>" — error
	frameNoop       = "8" // "8::" — noop
)

// Frame is a decoded Socket.IO-v0 message.
type Frame struct {
	Type    string // single-digit type code
	ID      string // message ID (empty when not present)
	Ack     bool   // true when the "+" ack-request flag is present in the ID field
	Endpoint string // usually empty for Trouter
	Data    string // raw body (may be JSON or plain text)
}

// Parse decodes a single Socket.IO-v0 message from the wire.
//
// Format: "<type>:<id>:<endpoint>:<data>"
// The id field may be "<N>+" (with ack-request) or empty.
// The first three colons are field separators; the data field may itself
// contain colons.
//
// Special case for Trouter: "3:::{json}" uses three colons before the JSON
// body (empty id, empty endpoint).
func Parse(raw string) (Frame, error) {
	if raw == "" {
		return Frame{}, fmt.Errorf("trouter/frame: empty message")
	}

	// Split on the first colon to get the type.
	typeEnd := strings.IndexByte(raw, ':')
	if typeEnd < 0 {
		return Frame{Type: raw}, nil
	}
	typ := raw[:typeEnd]
	rest := raw[typeEnd+1:]

	// Split on the second colon to get the id field.
	idEnd := strings.IndexByte(rest, ':')
	if idEnd < 0 {
		return Frame{Type: typ, ID: rest}, nil
	}
	idField := rest[:idEnd]
	rest = rest[idEnd+1:]

	// The id field may carry a "+" ack-request suffix.
	hasAck := strings.HasSuffix(idField, "+")
	msgID := strings.TrimSuffix(idField, "+")

	// Split on the third colon to separate endpoint from data.
	// Everything after the third colon is data (may contain more colons).
	epEnd := strings.IndexByte(rest, ':')
	var endpoint, data string
	if epEnd < 0 {
		endpoint = rest
	} else {
		endpoint = rest[:epEnd]
		data = rest[epEnd+1:]
	}

	return Frame{
		Type:     typ,
		ID:       msgID,
		Ack:      hasAck,
		Endpoint: endpoint,
		Data:     data,
	}, nil
}

// EncodeEvent builds a Socket.IO-v0 "5" (event) message.
// seq is the message sequence number; ackRequired determines whether to append "+".
// body is a pre-marshalled JSON string for the event payload.
//
//	5:<seq>+::{body}   (ack required)
//	5:<seq>::{body}    (no ack)
func EncodeEvent(seq int, ackRequired bool, body string) string {
	var sb strings.Builder
	sb.WriteString("5:")
	sb.WriteString(strconv.Itoa(seq))
	if ackRequired {
		sb.WriteByte('+')
	}
	sb.WriteString("::")
	sb.WriteString(body)
	return sb.String()
}

// EncodeAck builds a Socket.IO-v0 "3" (message) ack response for a server push.
// The server push uses type "3"; the ack is a "3" back with the same body format.
//
//	3:::{"id":<id>,"status":200,"body":""}
func EncodeAck(id string) string {
	// id may be a number or a string; always embed it as a JSON string to be safe.
	return `3:::{"id":"` + jsonEscape(id) + `","status":200,"body":""}`
}

// jsonEscape produces a JSON-safe string literal body (no surrounding quotes).
// Only escapes the characters that would break the inline JSON embedding.
func jsonEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\r`)
	s = strings.ReplaceAll(s, "\t", `\t`)
	return s
}
