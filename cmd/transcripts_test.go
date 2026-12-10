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
		{"AQMk event id as meeting", graph.Ref{Kind: graph.RefMeeting, MeetingID: "AQMkADI2YWY"}, transcriptRefEvent},
		{"online meeting id", graph.Ref{Kind: graph.RefMeeting, MeetingID: "MSo1"}, transcriptRefOnlineMeetingID},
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
	meetingRef := graph.Ref{Kind: graph.RefMeeting, MeetingID: "MSo1"}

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

func TestBrowserRecordingSelection(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	event := func(start, end string) *graph.CalendarEvent {
		return &graph.CalendarEvent{
			Start: graph.DateTimeTimeZone{DateTime: start, TimeZone: "UTC"},
			End:   graph.DateTimeTimeZone{DateTime: end, TimeZone: "UTC"},
		}
	}
	// Newest first, as FindAllMeetingRecordings returns them.
	recs := []graph.MeetingRecording{
		{URL: "https://contoso-my.sharepoint.com/oct29", CreatedAt: at("2026-10-29T15:43:55Z")},
		{URL: "https://graph.microsoft.com/v1.0/hosted", CreatedAt: at("2026-09-24T15:40:00Z")},
		{URL: "https://contoso-my.sharepoint.com/sep24", CreatedAt: at("2026-09-24T15:33:35Z")},
	}

	tests := []struct {
		name    string
		date    string
		event   *graph.CalendarEvent
		wantURL string // "" = no recording for the occurrence
	}{
		{"unrecorded occurrence does not fall back to an older one", "", event("2026-12-03T15:00:00.0000000", "2026-12-03T16:00:00.0000000"), ""},
		{"recorded occurrence", "", event("2026-10-29T14:00:00.0000000", "2026-10-29T15:00:00.0000000"), "https://contoso-my.sharepoint.com/oct29"},
		{"recording posted before the occurrence started is excluded", "", event("2026-10-29T16:00:00.0000000", "2026-10-29T17:00:00.0000000"), ""},
		{"graph-hosted URL is skipped for the SharePoint one", "", event("2026-09-24T14:00:00.0000000", "2026-09-24T15:00:00.0000000"), "https://contoso-my.sharepoint.com/sep24"},
		{"date overrides the event", "2026-10-29", event("2026-12-03T15:00:00.0000000", "2026-12-03T16:00:00.0000000"), "https://contoso-my.sharepoint.com/oct29"},
		{"date without a recording", "2026-10-30", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to, scoped, err := browserRecordingWindow(tt.date, tt.event)
			if err != nil || !scoped {
				t.Fatalf("window: scoped=%v err=%v", scoped, err)
			}
			got, ok := selectRecording(recs, from, to)
			if got.URL != tt.wantURL || ok != (tt.wantURL != "") {
				t.Fatalf("got %q ok=%v, want %q", got.URL, ok, tt.wantURL)
			}
		})
	}

	if _, _, scoped, err := browserRecordingWindow("", nil); err != nil || scoped {
		t.Fatalf("chat ref without --date must stay unscoped: scoped=%v err=%v", scoped, err)
	}
	if _, _, _, err := browserRecordingWindow("2026/10/29", nil); err == nil {
		t.Fatal("expected an error for a malformed --date")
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

	t.Run("plain note is last", func(t *testing.T) {
		withNote := result
		withNote.Note = "transcript scopes not granted; using browser source"
		var buf bytes.Buffer
		if err := renderTranscript(&buf, withNote, transcriptFetchFlags{}); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		if last := lines[len(lines)-1]; !strings.HasPrefix(last, "note: ") {
			t.Fatalf("note must be the last line, got %q\n%s", last, buf.String())
		}
	})

	t.Run("json note field", func(t *testing.T) {
		withNote := result
		withNote.Note = "graph failed; using browser source"
		var buf bytes.Buffer
		if err := renderTranscript(&buf, withNote, transcriptFetchFlags{JSON: true}); err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(buf.Bytes(), &obj); err != nil {
			t.Fatalf("JSON must stay parseable with a note: %v\n%s", err, buf.String())
		}
		if obj["note"] != withNote.Note {
			t.Fatalf("note = %v, want %q", obj["note"], withNote.Note)
		}
	})
}

func TestWriteTranscriptFile(t *testing.T) {
	t.Run("new directory with trailing slash", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "new")
		out := dir + string(os.PathSeparator)
		if err := validateTranscriptOutPath(out); err != nil {
			t.Fatal(err)
		}
		path, err := writeTranscriptFile(out, "hello", false, "2026-11-05-weekly-abc12345")
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(path) != dir {
			t.Fatalf("file %s not inside %s", path, dir)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "hello" {
			t.Fatalf("unexpected file content %q err %v", data, err)
		}
	})

	t.Run("two browser results get distinct names", func(t *testing.T) {
		dir := t.TempDir() + string(os.PathSeparator)
		first := transcriptResult{Topic: "Weekly", RecordingURL: "https://contoso-my.sharepoint.com/:v:/g/personal/alice/a", Plain: "one"}
		second := transcriptResult{Topic: "Weekly", RecordingURL: "https://contoso-my.sharepoint.com/:v:/g/personal/alice/b", Plain: "two"}

		p1, err := writeTranscriptFile(dir, first.Plain, false, transcriptFileBase(first))
		if err != nil {
			t.Fatal(err)
		}
		p2, err := writeTranscriptFile(dir, second.Plain, false, transcriptFileBase(second))
		if err != nil {
			t.Fatalf("second write to the same directory must succeed: %v", err)
		}
		if p1 == p2 {
			t.Fatalf("both recordings mapped to %s", p1)
		}
	})

	t.Run("refuses to overwrite", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "x.txt")
		if _, err := writeTranscriptFile(path, "one", false, "unused"); err != nil {
			t.Fatal(err)
		}
		if _, err := writeTranscriptFile(path, "two", false, "unused"); err == nil {
			t.Fatal("expected an overwrite refusal")
		}
	})

	t.Run("validate rejects existing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "x.txt")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := validateTranscriptOutPath(path); err == nil {
			t.Fatal("expected validation to reject an existing file")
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
		"Über Café":               "über-café",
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
