package graph

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestJoinWebURLFilter(t *testing.T) {
	joinURL := "https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0?context=%7B%22Tid%22%3A%2211112222-3333-4444-5555-666677778888%22%7D"
	want := "JoinWebUrl%20eq%20'https%253A%252F%252Fteams.microsoft.com%252Fl%252Fmeetup-join%252F19%253Ameeting_abc%2540thread.v2%252F0%253Fcontext%253D%257B%2522Tid%2522%253A%252211112222-3333-4444-5555-666677778888%2522%257D'"

	if got := JoinWebURLFilter(joinURL); got != want {
		t.Fatalf("JoinWebURLFilter mismatch\n got: %s\nwant: %s", got, want)
	}
}

func TestResolveOnlineMeetingID(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/me/onlineMeetings" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			if !strings.Contains(r.URL.RawQuery, "JoinWebUrl") {
				t.Errorf("missing JoinWebUrl filter: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{{"id": "MSoxMTExMjIyMi0zMzMzLTQ0NDQtNTU1NS02NjY2Nzc3Nzg4ODg"}},
			})
		}))
		defer cleanup()

		id, err := ResolveOnlineMeetingID(context.Background(), c, "https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0")
		if err != nil {
			t.Fatalf("ResolveOnlineMeetingID: %v", err)
		}
		if id != "MSoxMTExMjIyMi0zMzMzLTQ0NDQtNTU1NS02NjY2Nzc3Nzg4ODg" {
			t.Fatalf("unexpected id %q", id)
		}
	})

	t.Run("not found", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"value": []any{}})
		}))
		defer cleanup()

		_, err := ResolveOnlineMeetingID(context.Background(), c, "https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0")
		if !errors.Is(err, ErrOnlineMeetingNotFound) {
			t.Fatalf("expected ErrOnlineMeetingNotFound, got %v", err)
		}
	})

	t.Run("tenant disabled exposes inner code", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"Forbidden","message":"disabled","innerError":{"code":"GraphAccessToTranscriptsDisabled"}}}`))
		}))
		defer cleanup()

		_, err := ResolveOnlineMeetingID(context.Background(), c, "https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc%40thread.v2/0")
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) {
			t.Fatalf("expected HTTPError, got %v", err)
		}
		if httpErr.StatusCode != 403 || httpErr.InnerErrorCode != "GraphAccessToTranscriptsDisabled" {
			t.Fatalf("unexpected error: %+v", httpErr)
		}
	})
}

func TestListMeetingTranscripts(t *testing.T) {
	t.Run("single page", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/me/onlineMeetings/MS+abc/transcripts" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "t1", "createdDateTime": "2026-11-05T13:03:21Z"},
					{"id": "t2", "createdDateTime": "2026-11-05T14:03:21Z"},
				},
			})
		}))
		defer cleanup()

		list, err := ListMeetingTranscripts(context.Background(), c, "MS+abc")
		if err != nil {
			t.Fatalf("ListMeetingTranscripts: %v", err)
		}
		if len(list) != 2 || list[0].MeetingID != "MS+abc" {
			t.Fatalf("unexpected list: %+v", list)
		}
	})

	t.Run("paginates", func(t *testing.T) {
		var c *Client
		var cleanup func()
		c, cleanup = withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/me/onlineMeetings/MS1/transcripts" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"value":           []map[string]any{{"id": "t1", "createdDateTime": "2026-11-05T13:03:21Z"}},
					"@odata.nextLink": c.baseURL + "/next",
				})
				return
			}
			if r.URL.Path == "/next" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"value": []map[string]any{{"id": "t2", "createdDateTime": "2026-11-05T14:03:21Z"}},
				})
				return
			}
			t.Errorf("unexpected path %s", r.URL.Path)
		}))
		defer cleanup()

		list, err := ListMeetingTranscripts(context.Background(), c, "MS1")
		if err != nil {
			t.Fatalf("ListMeetingTranscripts: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("expected 2 transcripts, got %d", len(list))
		}
	})

	t.Run("empty", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"value": []any{}})
		}))
		defer cleanup()

		_, err := ListMeetingTranscripts(context.Background(), c, "MS1")
		if !errors.Is(err, ErrNoTranscripts) {
			t.Fatalf("expected ErrNoTranscripts, got %v", err)
		}
	})

	t.Run("escapes slash in meeting id", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.RequestURI, "MS%2Fabc") {
				t.Errorf("meeting ID slash was not escaped: %s", r.RequestURI)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{{"id": "t1", "createdDateTime": "2026-11-05T13:03:21Z"}},
			})
		}))
		defer cleanup()

		if _, err := ListMeetingTranscripts(context.Background(), c, "MS/abc"); err != nil {
			t.Fatalf("ListMeetingTranscripts: %v", err)
		}
	})
}

func TestGetTranscriptVTT(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("$format") != "text/vtt" {
				t.Errorf("missing format: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<v Alice Smith>Hi</v>\n"))
		}))
		defer cleanup()

		content, err := GetTranscriptVTT(context.Background(), c, "MS1", "t1")
		if err != nil {
			t.Fatalf("GetTranscriptVTT: %v", err)
		}
		if !IsVTT(content) {
			t.Fatalf("expected VTT, got %q", string(content))
		}
	})

	t.Run("retries unattributed when speaker attribution is disabled", func(t *testing.T) {
		var calls atomic.Int32
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Query().Get("$format") == "text/vtt" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"Forbidden","innerError":{"code":"SpeakerAttributionNotAllowed"}}}`))
				return
			}
			if r.Header.Get("Accept") != "application/vnd.microsoft.graph.transcript+text" {
				t.Errorf("unexpected Accept header %q", r.Header.Get("Accept"))
			}
			_, _ = w.Write([]byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n"))
		}))
		defer cleanup()

		content, err := GetTranscriptVTT(context.Background(), c, "MS1", "t1")
		if err != nil {
			t.Fatalf("GetTranscriptVTT: %v", err)
		}
		if !IsVTT(content) {
			t.Fatalf("expected VTT, got %q", string(content))
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 calls, got %d", calls.Load())
		}
	})

	t.Run("not found", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"NotFound"}}`))
		}))
		defer cleanup()

		_, err := GetTranscriptVTT(context.Background(), c, "MS1", "t1")
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != 404 {
			t.Fatalf("expected 404 HTTPError, got %v", err)
		}
	})

	t.Run("non-vtt response", func(t *testing.T) {
		c, cleanup := withTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"value":"not a transcript"}`))
		}))
		defer cleanup()

		if _, err := GetTranscriptVTT(context.Background(), c, "MS1", "t1"); err == nil {
			t.Fatal("expected an error for a non-VTT response")
		}
	})
}

func fakeAccessToken(payload string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	body := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return header + "." + body + ".signature"
}

func TestAccessTokenScopes(t *testing.T) {
	token := fakeAccessToken(`{"scp":"Mail.Read OnlineMeetings.Read OnlineMeetingTranscript.Read.All"}`)
	scopes, err := AccessTokenScopes(token)
	if err != nil {
		t.Fatalf("AccessTokenScopes: %v", err)
	}
	for _, want := range []string{"mail.read", "onlinemeetings.read", "onlinemeetingtranscript.read.all"} {
		if _, ok := scopes[want]; !ok {
			t.Fatalf("missing scope %q in %v", want, scopes)
		}
	}

	if _, err := AccessTokenScopes("opaque-token"); err == nil {
		t.Fatal("expected an error for a non-JWT token")
	}
}

func TestClientHasScopes(t *testing.T) {
	c := &Client{token: fakeAccessToken(`{"scp":"OnlineMeetings.Read OnlineMeetingTranscript.Read.All"}`)}
	if !c.HasScopes("OnlineMeetings.Read", "OnlineMeetingTranscript.Read.All") {
		t.Fatal("expected scopes to be granted")
	}
	if c.HasScopes("Mail.Read") {
		t.Fatal("did not expect Mail.Read to be granted")
	}
	if (&Client{token: "opaque"}).HasScopes("OnlineMeetings.Read") {
		t.Fatal("opaque token must not report scopes")
	}
}
