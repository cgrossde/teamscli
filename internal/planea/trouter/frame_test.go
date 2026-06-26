package trouter

import (
	"testing"
)

func TestParseFrame(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Frame
		wantErr bool
	}{
		{
			name:  "connect ack",
			input: "1::",
			want:  Frame{Type: "1", ID: "", Ack: false, Endpoint: "", Data: ""},
		},
		{
			name:  "heartbeat",
			input: "2::",
			want:  Frame{Type: "2", ID: "", Ack: false, Endpoint: "", Data: ""},
		},
		{
			name:  "message with JSON body",
			input: `3:::{"id":"1","url":"test"}`,
			want:  Frame{Type: "3", ID: "", Ack: false, Endpoint: "", Data: `{"id":"1","url":"test"}`},
		},
		{
			name:  "message with colons in body",
			input: `3:::{"url":"https://foo.bar/baz","id":"x"}`,
			want:  Frame{Type: "3", ID: "", Ack: false, Endpoint: "", Data: `{"url":"https://foo.bar/baz","id":"x"}`},
		},
		{
			name:  "event from client with ack",
			input: `5:1+::{"name":"ping"}`,
			want:  Frame{Type: "5", ID: "1", Ack: true, Endpoint: "", Data: `{"name":"ping"}`},
		},
		{
			name:  "event without ack",
			input: `5:2::{"name":"pong"}`,
			want:  Frame{Type: "5", ID: "2", Ack: false, Endpoint: "", Data: `{"name":"pong"}`},
		},
		{
			name:  "ack from server",
			input: "6:::1",
			want:  Frame{Type: "6", ID: "", Ack: false, Endpoint: "", Data: "1"},
		},
		{
			name:  "ack with sequence",
			input: "6:1+::",
			want:  Frame{Type: "6", ID: "1", Ack: true, Endpoint: "", Data: ""},
		},
		{
			name:  "noop",
			input: "8::",
			want:  Frame{Type: "8", ID: "", Ack: false, Endpoint: "", Data: ""},
		},
		{
			name:  "empty body",
			input: "3:::",
			want:  Frame{Type: "3", ID: "", Ack: false, Endpoint: "", Data: ""},
		},
		{
			name:    "empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:  "missing colons",
			input: "5",
			want:  Frame{Type: "5", ID: "", Ack: false, Endpoint: "", Data: ""},
		},
		{
			name:  "high sequence number with ack",
			input: `5:9999+::{"name":"user.authenticate","args":[]}`,
			want:  Frame{Type: "5", ID: "9999", Ack: true, Endpoint: "", Data: `{"name":"user.authenticate","args":[]}`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse(%q): expected error, got nil", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): unexpected error: %v", tt.input, err)
			}
			if got.Type != tt.want.Type {
				t.Errorf("Type: got %q want %q", got.Type, tt.want.Type)
			}
			if got.ID != tt.want.ID {
				t.Errorf("ID: got %q want %q", got.ID, tt.want.ID)
			}
			if got.Ack != tt.want.Ack {
				t.Errorf("Ack: got %v want %v", got.Ack, tt.want.Ack)
			}
			if got.Endpoint != tt.want.Endpoint {
				t.Errorf("Endpoint: got %q want %q", got.Endpoint, tt.want.Endpoint)
			}
			if got.Data != tt.want.Data {
				t.Errorf("Data: got %q want %q", got.Data, tt.want.Data)
			}
		})
	}
}

func TestEncodeEvent(t *testing.T) {
	tests := []struct {
		seq      int
		ack      bool
		body     string
		expected string
	}{
		{1, true, `{"name":"ping"}`, `5:1+::{"name":"ping"}`},
		{2, false, `{"name":"pong"}`, `5:2::{"name":"pong"}`},
		{42, true, `{"name":"user.authenticate","args":[]}`, `5:42+::{"name":"user.authenticate","args":[]}`},
		{0, false, "", "5:0::"},
	}

	for _, tt := range tests {
		got := EncodeEvent(tt.seq, tt.ack, tt.body)
		if got != tt.expected {
			t.Errorf("EncodeEvent(%d, %v, %q) = %q want %q", tt.seq, tt.ack, tt.body, got, tt.expected)
		}
	}
}

func TestEncodeAck(t *testing.T) {
	tests := []struct {
		id       string
		expected string
	}{
		{"1", `3:::{"id":"1","status":200,"body":""}`},
		{"abc-123", `3:::{"id":"abc-123","status":200,"body":""}`},
		{"id with \"quotes\"", `3:::{"id":"id with \"quotes\"","status":200,"body":""}`},
	}

	for _, tt := range tests {
		got := EncodeAck(tt.id)
		if got != tt.expected {
			t.Errorf("EncodeAck(%q) = %q want %q", tt.id, got, tt.expected)
		}
	}
}

func TestParseRoundtrip(t *testing.T) {
	// Encode an event then parse it back — fields must survive.
	original := `{"name":"user.activity","args":[{"state":"active","cv":"abc.0.1"}]}`
	encoded := EncodeEvent(7, true, original)
	frame, err := Parse(encoded)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if frame.Type != "5" {
		t.Errorf("Type: got %q want 5", frame.Type)
	}
	if frame.ID != "7" {
		t.Errorf("ID: got %q want 7", frame.ID)
	}
	if !frame.Ack {
		t.Error("Ack: expected true")
	}
	if frame.Data != original {
		t.Errorf("Data: got %q want %q", frame.Data, original)
	}
}
