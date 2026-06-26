package sharepoint

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/blobcache"
)

func TestFetchBlob_NonSharePointURL(t *testing.T) {
	tm := NewTokenManager("__noprofile__")
	_, _, err := FetchBlob(context.Background(), tm, "https://example.com/file.pdf")
	if err == nil {
		t.Fatal("expected error for non-SharePoint URL")
	}
}

// testFetchWithBearer mirrors the HTTP part of FetchBlob for unit testing,
// without requiring a real sharepoint.com host.
func testFetchWithBearer(ctx context.Context, fileURL, bearer string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("User-Agent", "teamscli")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(snippet))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(blobcache.MaxBytes)+1))
	if err != nil {
		return nil, "", err
	}
	ext := extFromResponse(resp, fileURL)
	return data, ext, nil
}

func TestFetchBlob_HTTPLayer_HappyPath(t *testing.T) {
	pdfData := []byte("%PDF-1.4 fake pdf content")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.WriteHeader(http.StatusOK)
		w.Write(pdfData)
	}))
	defer ts.Close()

	data, _, err := testFetchWithBearer(context.Background(), ts.URL+"/file.pdf", "tok")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(data) != len(pdfData) {
		t.Errorf("data length: got %d, want %d", len(data), len(pdfData))
	}
}

func TestFetchBlob_HTTPLayer_401(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("Unauthorized"))
	}))
	defer ts.Close()

	_, _, err := testFetchWithBearer(context.Background(), ts.URL+"/file.pdf", "bad-tok")
	if err == nil {
		t.Fatal("expected error for 401")
	}
}

func TestFetchBlob_TokenCacheHit(t *testing.T) {
	tm := NewTokenManager("__noprofile__")
	// Pre-populate cache; GetToken should return it without calling keychain.
	tm.cache["contoso.sharepoint.com"] = cachedToken{
		value:     "cached-tok",
		expiresAt: time.Now().Add(time.Hour),
	}

	tok, err := tm.GetToken(context.Background(), "contoso.sharepoint.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tok != "cached-tok" {
		t.Errorf("got %q, want \"cached-tok\"", tok)
	}
}
