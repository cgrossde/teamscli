package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
)

type stubScopes map[string]bool

func (s stubScopes) HasScopes(scopes ...string) bool {
	for _, scope := range scopes {
		if !s[scope] {
			return false
		}
	}
	return true
}

func TestClassifyTranscriptRef(t *testing.T) {
	tests := []struct {
		name string
		ref  graph.Ref
		want transcriptRefKind
	}{
		{"chat", graph.Ref{Kind: graph.RefChat, ChatID: "19:abc@thread.v2"}, transcriptRefChat},
		{"transcript", graph.Ref{Kind: graph.RefTranscript, MeetingID: "MS1", TranscriptID: "t1"}, transcriptRefTranscript},
		{"event", graph.Ref{Kind: graph.RefEvent, EventID: "AAMk1"}, transcriptRefEvent},
		{"join url", graph.Ref{Kind: graph.RefMeeting, MeetingID: "https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0"}, transcriptRefJoinURL},
		{"event id as meeting", graph.Ref{Kind: graph.RefMeeting, MeetingID: "AAMk1"}, transcriptRefEvent},
		{"online meeting id", graph.Ref{Kind: graph.RefMeeting, MeetingID: "MS1"}, transcriptRefOnlineMeetingID},
		{"unsupported", graph.Ref{Kind: graph.RefUser, UserID: "alice.smith@contoso.com"}, transcriptRefUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyTranscriptRef(tt.ref); got != tt.want {
				t.Fatalf("classifyTranscriptRef = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestChooseTranscriptSource(t *testing.T) {
	graphScopes := stubScopes{
		scopeOnlineMeetingsRead: true,
		scopeTranscriptRead:     true,
	}
	none := stubScopes{}

	eventRef := graph.Ref{Kind: graph.RefEvent, EventID: "AAMk1"}
	chatRef := graph.Ref{Kind: graph.RefChat, ChatID: "19:abc@thread.v2"}
	transcriptRef := graph.Ref{Kind: graph.RefTranscript, MeetingID: "MS1", TranscriptID: "t1"}
	meetingRef := graph.Ref{Kind: graph.RefMeeting, MeetingID: "MS1"}

	tests := []struct {
		name      string
		scopes    stubScopes
		ref       graph.Ref
		requested string
		want      transcriptSource
		wantNote  bool
		wantErr   bool
	}{
		{"chat auto", none, chatRef, "auto", transcriptSourceBrowser, false, false},
		{"event auto no scopes falls back", none, eventRef, "auto", transcriptSourceBrowser, true, false},
		{"event auto with scopes", graphScopes, eventRef, "auto", transcriptSourceGraph, false, false},
		{"transcript auto no scopes errors", none, transcriptRef, "auto", "", false, true},
		{"transcript auto with scopes", graphScopes, transcriptRef, "auto", transcriptSourceGraph, false, false},
		{"online meeting auto with scopes", graphScopes, meetingRef, "auto", transcriptSourceGraph, false, false},
		{"online meeting auto no scopes errors", none, meetingRef, "auto", "", false, true},
		{"chat forced graph errors", graphScopes, chatRef, "graph", "", false, true},
		{"transcript forced browser errors", graphScopes, transcriptRef, "browser", "", false, true},
		{"event forced browser", graphScopes, eventRef, "browser", transcriptSourceBrowser, false, false},
		{"invalid source", graphScopes, eventRef, "sideways", "", false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, note, err := chooseTranscriptSource(tt.scopes, tt.ref, tt.requested)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("source = %v, want %v", got, tt.want)
			}
			if tt.wantNote && note == "" {
				t.Fatal("expected a fallback note")
			}
			if !tt.wantNote && note != "" {
				t.Fatalf("unexpected note %q", note)
			}
		})
	}
}

func TestSelectTranscript(t *testing.T) {
	list := []graph.Transcript{
		{ID: "t1", CreatedDateTime: "2026-11-05T13:00:00Z"},
		{ID: "t2", CreatedDateTime: "2026-11-06T13:00:00Z"},
		{ID: "t3", CreatedDateTime: "2026-11-06T15:00:00Z"},
	}

	got, err := selectTranscript(append([]graph.Transcript(nil), list...), "t1", "")
	if err != nil || got.ID != "t1" {
		t.Fatalf("id selection: got %v, err %v", got, err)
	}

	got, err = selectTranscript(append([]graph.Transcript(nil), list...), "", "2026-11-06")
	if err != nil || got.ID != "t3" {
		t.Fatalf("date selection: got %v, err %v", got, err)
	}

	got, err = selectTranscript(append([]graph.Transcript(nil), list...), "", "")
	if err != nil || got.ID != "t3" {
		t.Fatalf("newest selection: got %v, err %v", got, err)
	}

	if _, err := selectTranscript(append([]graph.Transcript(nil), list...), "", "2026-11-07"); err == nil {
		t.Fatal("expected an error for a date with no transcript")
	}
	if _, err := selectTranscript(append([]graph.Transcript(nil), list...), "missing", ""); err == nil {
		t.Fatal("expected an error for a missing transcript id")
	}
}

func TestRenderTranscript(t *testing.T) {
	result := transcriptResult{
		Source:          "graph",
		Topic:           "Weekly Engineering Sync",
		MeetingID:       "MS1",
		TranscriptID:    "t1",
		CreatedDateTime: "2026-11-05T13:03:21Z",
		Plain:           "Alice Smith: hello",
		VTT:             "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<v Alice Smith>hello</v>\n",
		MeetingEnd:      time.Date(2026, 11, 5, 14, 0, 0, 0, time.UTC),
	}

	t.Run("plain text", func(t *testing.T) {
		var buf bytes.Buffer
		if err := renderTranscript(&buf, result, transcriptFetchFlags{}); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		if !strings.Contains(out, "=== Weekly Engineering Sync ===") || !strings.Contains(out, "Alice Smith: hello") {
			t.Fatalf("unexpected output:\n%s", out)
		}
	})

	t.Run("plain vtt", func(t *testing.T) {
		var buf bytes.Buffer
		if err := renderTranscript(&buf, result, transcriptFetchFlags{VTT: true}); err != nil {
			t.Fatal(err)
		}
		if buf.String() != result.VTT {
			t.Fatalf("unexpected VTT output: %q", buf.String())
		}
	})

	t.Run("json transcript", func(t *testing.T) {
		var buf bytes.Buffer
		if err := renderTranscript(&buf, result, transcriptFetchFlags{JSON: true}); err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(buf.Bytes(), &obj); err != nil {
			t.Fatal(err)
		}
		if obj["source"] != "graph" || obj["meetingId"] != "MS1" || obj["transcript"] != result.Plain {
			t.Fatalf("unexpected JSON: %v", obj)
		}
		if _, ok := obj["vtt"]; ok {
			t.Fatal("vtt must not be present without --vtt")
		}
	})

	t.Run("json vtt", func(t *testing.T) {
		var buf bytes.Buffer
		if err := renderTranscript(&buf, result, transcriptFetchFlags{JSON: true, VTT: true}); err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(buf.Bytes(), &obj); err != nil {
			t.Fatal(err)
		}
		if obj["vtt"] != result.VTT {
			t.Fatalf("unexpected vtt JSON: %v", obj)
		}
		if _, ok := obj["transcript"]; ok {
			t.Fatal("transcript must not be present with --vtt")
		}
	})
}

func TestTranscriptSlug(t *testing.T) {
	tests := map[string]string{
		"Weekly Engineering Sync": "weekly-engineering-sync",
		"  Foo -- Bar!! Baz  ":    "foo-bar-baz",
		"":                        "meeting",
		"!!!":                     "meeting",
		"a-b_c.d":                 "a-b-c-d",
		"Über Café":               "ber-caf",
	}
	for in, want := range tests {
		if got := transcriptSlug(in); got != want {
			t.Fatalf("transcriptSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAcquireDateRange(t *testing.T) {
	start, end, err := acquireDateRange("2026-11-01", "2026-11-03")
	if err != nil {
		t.Fatal(err)
	}
	if got := end.Sub(start).Hours() / 24; got != 2 {
		t.Fatalf("expected a 3-day inclusive range, got %v days", got)
	}

	if _, _, err := acquireDateRange("2026-11-03", "2026-11-01"); err == nil {
		t.Fatal("expected reversed range to fail")
	}
	if _, _, err := acquireDateRange("2026-10-01", "2026-11-15"); err == nil {
		t.Fatal("expected >31 day range to fail")
	}
	if _, _, err := acquireDateRange("", ""); err == nil {
		t.Fatal("expected missing --since to fail")
	}
}

func TestWriteAcquireFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.vtt")

	if err := writeAcquireFile(path, []byte("one"), false); err != nil {
		t.Fatal(err)
	}
	if err := writeAcquireFile(path, []byte("two"), false); err == nil {
		t.Fatal("expected an overwrite refusal")
	}
	if err := writeAcquireFile(path, []byte("two"), true); err != nil {
		t.Fatalf("force overwrite: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "two" {
		t.Fatalf("unexpected content %q", data)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", fi.Mode().Perm())
	}
}

func TestManifestRoundTripAndVerify(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tx.txt")
	if err := os.WriteFile(path, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := sha256File(path)
	if err != nil {
		t.Fatal(err)
	}

	manifest := &transcriptManifest{
		Version: 1,
		Downloaded: map[string]transcriptManifestEntry{
			"MS1:t1": {
				MeetingID:       "MS1",
				TranscriptID:    "t1",
				CreatedDateTime: "2026-11-05T13:03:21Z",
				CleanedFilename: "tx.txt",
				CleanedSHA256:   sum,
			},
		},
	}
	if err := saveTranscriptManifest(dir, manifest); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadTranscriptManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry := loaded.Downloaded["MS1:t1"]
	if entry.TranscriptID != "t1" {
		t.Fatalf("unexpected manifest entry: %+v", entry)
	}

	ok, err := verifyTranscriptEntry(dir, entry)
	if err != nil || !ok {
		t.Fatalf("expected valid entry, ok=%v err=%v", ok, err)
	}

	entry.CleanedSHA256 = "deadbeef"
	if _, err := verifyTranscriptEntry(dir, entry); err == nil {
		t.Fatal("expected a hash mismatch error")
	}

	entry.CleanedFilename = "missing.txt"
	entry.CleanedSHA256 = "whatever"
	ok, err = verifyTranscriptEntry(dir, entry)
	if err != nil || ok {
		t.Fatalf("expected missing file to request a re-download, ok=%v err=%v", ok, err)
	}
}
