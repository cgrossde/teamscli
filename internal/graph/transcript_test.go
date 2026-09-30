package graph

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFindAllMeetingRecordingsReturnsOnlySuccessfulEvents(t *testing.T) {
	messages := []map[string]any{
		recordingEvent("1", "chunkFinished", "https://graph.microsoft.com/v1.0/chats/example/recording"),
		recordingEvent("2", "success", "https://contoso-my.sharepoint.com/:v:/p/alice_smith/example"),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/messages") {
			t.Fatalf("unexpected request path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": messages})
	})

	client, cleanup := withTestServer(t, handler)
	defer cleanup()

	recordings, err := FindAllMeetingRecordings(context.Background(), client, "19:abc123@thread.v2")
	if err != nil {
		t.Fatalf("FindAllMeetingRecordings: %v", err)
	}
	if len(recordings) != 1 {
		t.Fatalf("expected one completed recording, got %d", len(recordings))
	}
	if recordings[0].URL != "https://contoso-my.sharepoint.com/:v:/p/alice_smith/example" {
		t.Errorf("unexpected recording URL %q", recordings[0].URL)
	}
}

func TestFindMeetingRecordingURLSkipsIncompleteEvents(t *testing.T) {
	messages := []map[string]any{
		recordingEvent("1", "chunkFinished", "https://contoso-my.sharepoint.com/:v:/p/alice_smith/incomplete"),
		recordingEvent("2", "success", "https://contoso-my.sharepoint.com/:v:/p/alice_smith/complete"),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/messages") {
			_ = json.NewEncoder(w).Encode(map[string]any{"value": messages})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"topic": "Engineering Sync"})
	})

	client, cleanup := withTestServer(t, handler)
	defer cleanup()

	info, err := FindMeetingRecordingURL(context.Background(), client, "19:abc123@thread.v2")
	if err != nil {
		t.Fatalf("FindMeetingRecordingURL: %v", err)
	}
	if info.RecordingURL != "https://contoso-my.sharepoint.com/:v:/p/alice_smith/complete" {
		t.Errorf("unexpected recording URL %q", info.RecordingURL)
	}
}

func recordingEvent(id, status, recordingURL string) map[string]any {
	return map[string]any{
		"id":              id,
		"messageType":     "unknownFutureValue",
		"createdDateTime": "2026-09-08T10:00:00Z",
		"eventDetail": map[string]any{
			"@odata.type":              "#microsoft.graph.callRecordingEventMessageDetail",
			"callRecordingStatus":      status,
			"callRecordingUrl":         recordingURL,
			"callRecordingDisplayName": "Engineering Sync Recording.mp4",
			"callRecordingDuration":    "PT30M",
		},
	}
}
