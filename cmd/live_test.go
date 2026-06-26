package cmd

import (
	"strings"
	"testing"

	"github.com/cgrossde/teamscli/internal/planea/trouter"
)

// TestLiveCmd_TypeValidation tests that unknown --type values are rejected
// before any keychain or network call.
func TestLiveCmd_TypeValidation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "unknown type",
			args:    []string{"live", "--type", "unknown"},
			wantErr: "unknown --type",
		},
		{
			name:    "calendar type redirected",
			args:    []string{"live", "--type", "calendar"},
			wantErr: "teamscli activity",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewLiveCmd()
			cmd.SetOut(new(strings.Builder))
			cmd.SetErr(new(strings.Builder))
			cmd.SetArgs(tt.args[1:]) // skip "live" prefix

			err := cmd.Execute()
			if err == nil {
				if tt.wantErr != "" {
					t.Errorf("expected error containing %q, got nil", tt.wantErr)
				}
				return
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain expected %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// TestLiveCmd_InRefParsing tests resolveInRef validation without keychain access.
func TestLiveCmd_InRefParsing(t *testing.T) {
	tests := []struct {
		name    string
		ref     string
		wantErr string
	}{
		{
			name: "valid chat ref with native ID",
			ref:  "chat:19:abc123@unq.gbl.spaces",
		},
		{
			name: "valid channel ref",
			ref:  "team:abc/channel:def",
		},
		{
			name: "valid channel: prefix",
			ref:  "channel:19:foo@thread.tacv2",
		},
		{
			name:    "empty chat ID",
			ref:     "chat:",
			wantErr: "empty chat ID",
		},
		{
			name:    "unsupported prefix",
			ref:     "mail:12345",
			wantErr: "unsupported ref format",
		},
		{
			name:    "team ref without channel",
			ref:     "team:abc123",
			wantErr: "unsupported ref format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Use an empty profile — resolveInRef only hits keychain for short IDs.
			// Our test refs are either native IDs (long) or short IDs that won't
			// be in a real cache. A missing cache just returns the raw ID.
			result, err := resolveInRef(tt.ref, "test-profile-that-does-not-exist")
			if tt.wantErr != "" {
				if err == nil {
					t.Errorf("expected error containing %q, got result %q", tt.wantErr, result)
					return
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

// TestPresenceSetCmd_StateValidation tests that invalid presence states are
// rejected before any keychain or network access.
func TestPresenceSetCmd_StateValidation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "invalid state",
			args:    []string{"set", "online"},
			wantErr: "invalid state",
		},
		{
			name:    "too many args",
			args:    []string{"set", "active", "extra"},
			wantErr: "accepts 1 arg",
		},
		{
			name:    "no args",
			args:    []string{"set"},
			wantErr: "accepts 1 arg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newPresenceSetCmd()
			cmd.SetOut(new(strings.Builder))
			cmd.SetErr(new(strings.Builder))
			cmd.SetArgs(tt.args[1:]) // skip "set"

			err := cmd.Execute()
			if err == nil {
				if tt.wantErr != "" {
					t.Errorf("expected error containing %q, got nil", tt.wantErr)
				}
				return
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// TestFormatEventTime tests the time formatting helper.
func TestFormatEventTime(t *testing.T) {
	got := formatEventTime("2026-06-03T14:32:01Z")
	// The exact time depends on local timezone; just ensure it is a valid HH:MM.
	if len(got) != 5 || got[2] != ':' {
		t.Errorf("formatEventTime: expected HH:MM format, got %q", got)
	}
}

// TestWriteLivePlain_MessageEvent tests plain-text rendering for a message event.
func TestWriteLivePlain_MessageEvent(t *testing.T) {
	ev := liveTestEvent("message", "sent a message", "Alice Smith", "chat:abc123", "")
	var sb strings.Builder
	writeLivePlain(&sb, ev)
	out := sb.String()
	if !strings.Contains(out, "Alice Smith") {
		t.Errorf("expected actor name in output: %q", out)
	}
	if !strings.Contains(out, "sent a message") {
		t.Errorf("expected event name in output: %q", out)
	}
	if !strings.Contains(out, "teamscli read") {
		t.Errorf("expected drill-down hint in output: %q", out)
	}
}

// TestWriteLivePlain_PresenceEvent tests plain-text rendering for a presence event.
func TestWriteLivePlain_PresenceEvent(t *testing.T) {
	ev := trouter.Event{
		EventName:       "presence changed",
		Type:            "presence",
		Subtype:         "",
		MRI:             "8:orgid:bob",
		CreatedDateTime: "2026-06-03T14:32:01Z",
		Availability:    "Busy",
		Activity:        "InACall",
	}
	var sb strings.Builder
	writeLivePlain(&sb, ev)
	out := sb.String()
	if !strings.Contains(out, "Busy") {
		t.Errorf("expected Busy in presence output: %q", out)
	}
	if !strings.Contains(out, "InACall") {
		t.Errorf("expected InACall in presence output: %q", out)
	}
}

// TestWriteLivePlain_Reconnect tests that reconnect events render correctly.
func TestWriteLivePlain_Reconnect(t *testing.T) {
	ev := trouter.Event{
		Type:            trouter.TypeReconnect,
		CreatedDateTime: "2026-06-03T14:32:01Z",
	}
	var sb strings.Builder
	writeLivePlain(&sb, ev)
	if !strings.Contains(sb.String(), "reconnected") {
		t.Errorf("expected 'reconnected' in output: %q", sb.String())
	}
}

// liveTestEvent builds a minimal trouter.Event for testing plain-text output.
func liveTestEvent(typ, eventName, from, ref, sourceRef string) trouter.Event {
	if sourceRef == "" {
		sourceRef = ref + ":1700000000123"
	}
	b := false
	return trouter.Event{
		EventName:       eventName,
		Type:            typ,
		Subtype:         "",
		From:            from,
		CreatedDateTime: "2026-06-03T14:32:01Z",
		IsRead:          &b,
		Surface:         "chat",
		ChatID:          "19:abc123@unq.gbl.spaces",
		Ref:             ref,
		SourceRef:       sourceRef,
	}
}
