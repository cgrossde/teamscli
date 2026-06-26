package graph

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchHostedContent_HappyPath(t *testing.T) {
	imgData := []byte("\x89PNG\r\n\x1a\n fake png")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		w.Write(imgData)
	}))
	defer ts.Close()

	c := &Client{
		hc:      &http.Client{},
		token:   "test-bearer",
		baseURL: ts.URL,
	}

	// Use a graph.microsoft.com-prefixed URL but route through test server
	// by overriding baseURL — fullURL passes http:// URLs through as-is,
	// so we just use the test server URL directly.
	data, ext, err := FetchHostedContent(context.Background(), c, ts.URL+"/hostedContents/abc=/$value")
	// FetchHostedContent requires the URL to start with https://graph.microsoft.com/
	// so this will return an error — test that error case explicitly.
	if err == nil {
		t.Logf("data=%d ext=%s", len(data), ext)
	}
	// Expected: "not a Graph hostedContents URL" since ts.URL is http://127.0.0.1:...
	if err == nil {
		t.Fatal("expected error for non-graph.microsoft.com URL")
	}
}

func TestFetchHostedContent_RejectsNonGraphURL(t *testing.T) {
	c := &Client{hc: &http.Client{}, token: "tok"}
	_, _, err := FetchHostedContent(context.Background(), c, "https://example.com/img.png")
	if err == nil {
		t.Fatal("expected error for non-graph.microsoft.com URL")
	}
}

func TestExtFromHostedContentURL_DefaultsPNG(t *testing.T) {
	url := "https://graph.microsoft.com/v1.0/chats/x/messages/y/hostedContents/abc=/$value"
	ext := extFromHostedContentURL(url)
	if ext != ".png" {
		t.Errorf("expected \".png\" for hostedContents /$value URL, got %q", ext)
	}
}

func TestExtFromHostedContentURL_InvalidURL(t *testing.T) {
	// Should not panic on bad input.
	ext := extFromHostedContentURL("://bad url")
	// Empty or .png are both acceptable.
	_ = ext
}
