package trouter

import (
	"os"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %q: %v", name, err)
	}
	return data
}

func TestParseMessaging_Message(t *testing.T) {
	body := readFixture(t, "messaging_message.json")
	events, err := parseMessaging(body, "8:orgid:self-uuid")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	ev := events[0]

	if ev.Type != "message" {
		t.Errorf("Type: got %q want %q", ev.Type, "message")
	}
	if ev.From != "Alice Smith" {
		t.Errorf("From: got %q want %q", ev.From, "Alice Smith")
	}
	if ev.FromMRI != "8:orgid:alice-uuid" {
		t.Errorf("FromMRI: got %q want %q", ev.FromMRI, "8:orgid:alice-uuid")
	}
	if ev.Surface != "chat" {
		t.Errorf("Surface: got %q want %q", ev.Surface, "chat")
	}
	if ev.ChatID == "" {
		t.Error("ChatID should be non-empty for a chat message")
	}
	if ev.ClientMessageId != "msg-client-id-001" {
		t.Errorf("ClientMessageId: got %q want %q", ev.ClientMessageId, "msg-client-id-001")
	}
	if ev.EventName != "sent a message" {
		t.Errorf("EventName: got %q want %q", ev.EventName, "sent a message")
	}
	if ev.IsRead == nil || *ev.IsRead != false {
		t.Error("IsRead should be pointer to false")
	}
	if ev.CreatedDateTime == "" {
		t.Error("CreatedDateTime should be set")
	}
}

func TestParseMessaging_Mention(t *testing.T) {
	body := readFixture(t, "messaging_message.json")
	// Simulate self-mention: self MRI matches a substring in the content.
	// Our fixture content is "Hi, can you check the deploy?" — no MRI.
	// Use a self MRI that won't match → should be "message", not "mention".
	events, err := parseMessaging(body, "8:orgid:self-uuid")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) == 0 {
		t.Fatal("expected events")
	}
	if events[0].Type != "message" {
		t.Errorf("expected 'message' when selfMRI not in content, got %q", events[0].Type)
	}
}

func TestParseMessaging_Reaction(t *testing.T) {
	body := readFixture(t, "messaging_reaction.json")
	events, err := parseMessaging(body, "")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 reaction event, got %d", len(events))
	}
	ev := events[0]
	if ev.Type != "reaction" {
		t.Errorf("Type: got %q want %q", ev.Type, "reaction")
	}
	if ev.Subtype != "like" {
		t.Errorf("Subtype: got %q want %q", ev.Subtype, "like")
	}
	if ev.Emoji != "👍" {
		t.Errorf("Emoji: got %q want 👍", ev.Emoji)
	}
	if ev.EventName != "reacted 👍" {
		t.Errorf("EventName: got %q want %q", ev.EventName, "reacted 👍")
	}
	if ev.From != "Bob Jones" {
		t.Errorf("From: got %q want %q", ev.From, "Bob Jones")
	}
}

func TestParseMessaging_Edit(t *testing.T) {
	body := readFixture(t, "messaging_edit.json")
	events, err := parseMessaging(body, "")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 edit event, got %d", len(events))
	}
	ev := events[0]
	if ev.Type != "edit" {
		t.Errorf("Type: got %q want %q", ev.Type, "edit")
	}
	if ev.EventName != "edited message" {
		t.Errorf("EventName: got %q want %q", ev.EventName, "edited message")
	}
	if ev.From != "Alice Smith" {
		t.Errorf("From: got %q want %q", ev.From, "Alice Smith")
	}
}

func TestParseMessaging_Delete(t *testing.T) {
	body := readFixture(t, "messaging_delete.json")
	events, err := parseMessaging(body, "")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 delete event, got %d", len(events))
	}
	ev := events[0]
	if ev.Type != "delete" {
		t.Errorf("Type: got %q want %q", ev.Type, "delete")
	}
	if ev.EventName != "deleted message" {
		t.Errorf("EventName: got %q want %q", ev.EventName, "deleted message")
	}
}

func TestParseMessaging_ChannelSurface(t *testing.T) {
	body := readFixture(t, "messaging_channel.json")
	events, err := parseMessaging(body, "")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	ev := events[0]
	if ev.Surface != "channel" {
		t.Errorf("Surface: got %q want %q", ev.Surface, "channel")
	}
	if ev.ChatID != "" {
		t.Errorf("ChatID should be empty for channel event, got %q", ev.ChatID)
	}
	if ev.Channel == nil {
		t.Error("Channel ref should be set for channel event")
	}
}

func TestParseMessaging_NonEventMessage(t *testing.T) {
	body := []byte(`{"type":"ThreadActivity/MemberAdded","id":"1"}`)
	events, err := parseMessaging(body, "")
	if err != nil {
		t.Fatalf("parseMessaging: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("expected 0 events for non-EventMessage, got %d", len(events))
	}
}

func TestParsePresence(t *testing.T) {
	body := readFixture(t, "presence.json")
	events, err := parsePresence(body)
	if err != nil {
		t.Fatalf("parsePresence: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 presence events, got %d", len(events))
	}

	ev0 := events[0]
	if ev0.Type != "presence" {
		t.Errorf("Type: got %q want %q", ev0.Type, "presence")
	}
	if ev0.MRI != "8:orgid:bob-uuid" {
		t.Errorf("MRI: got %q want %q", ev0.MRI, "8:orgid:bob-uuid")
	}
	if ev0.Availability != "Busy" {
		t.Errorf("Availability: got %q want %q", ev0.Availability, "Busy")
	}
	if ev0.Activity != "InACall" {
		t.Errorf("Activity: got %q want %q", ev0.Activity, "InACall")
	}
	if ev0.EventName != "presence changed" {
		t.Errorf("EventName: got %q want %q", ev0.EventName, "presence changed")
	}
	if ev0.CreatedDateTime == "" {
		t.Error("CreatedDateTime should be set")
	}

	ev1 := events[1]
	if ev1.MRI != "8:orgid:carol-uuid" {
		t.Errorf("MRI[1]: got %q want %q", ev1.MRI, "8:orgid:carol-uuid")
	}
	if ev1.Availability != "Available" {
		t.Errorf("Availability[1]: got %q want %q", ev1.Availability, "Available")
	}
}

func TestThreadIDFromConvLink(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{
			"https://chatsvcagg.teams.microsoft.com/v1/users/ME/conversations/19:abc@unq.gbl.spaces",
			"19:abc@unq.gbl.spaces",
		},
		{
			"https://chatsvcagg.teams.microsoft.com/v1/teams/19:ch@thread.tacv2/conversations/19:ch@thread.tacv2",
			"19:ch@thread.tacv2",
		},
		{"", ""},
		{"nopath", "nopath"},
	}
	for _, tt := range tests {
		got := threadIDFromConvLink(tt.input)
		if got != tt.want {
			t.Errorf("threadIDFromConvLink(%q) = %q want %q", tt.input, got, tt.want)
		}
	}
}

func TestEmojiFor(t *testing.T) {
	if got := emojiFor("like"); got != "👍" {
		t.Errorf("like: got %q want 👍", got)
	}
	if got := emojiFor("heart"); got != "❤️" {
		t.Errorf("heart: got %q", got)
	}
	if got := emojiFor("unknown"); got != "unknown" {
		t.Errorf("unknown: got %q want 'unknown'", got)
	}
}

func TestParseComposetime(t *testing.T) {
	// 7-digit sub-second precision.
	got := parseComposetime("2026-06-03T14:32:01.1234567Z")
	if got == "" {
		t.Error("expected non-empty result")
	}
	// Should be parseable as RFC 3339.
	if len(got) < 20 {
		t.Errorf("expected RFC3339 format, got %q", got)
	}

	// Empty input returns current time.
	ts := parseComposetime("")
	if ts == "" {
		t.Error("empty input should return current timestamp")
	}
}
