package sharepoint

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTenantHostFromURL(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://contoso.sharepoint.com/sites/proj/doc.pdf", "contoso.sharepoint.com"},
		{"https://CONTOSO.SharePoint.COM/doc", "contoso.sharepoint.com"},
		{"https://contoso.com/file", ""},
		{"http://contoso.sharepoint.com/file", ""},
		{"not-a-url", ""},
		{"https://contoso.sharepoint.com", "contoso.sharepoint.com"},
		{"ftp://contoso.sharepoint.com/file", ""},
	}
	for _, tc := range tests {
		got := TenantHostFromURL(tc.url)
		if got != tc.want {
			t.Errorf("TenantHostFromURL(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestPostSharePointToken_InvalidGrant(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid_grant","error_codes":[70008],"error_description":"AADSTS70008: expired"}`))
	}))
	defer ts.Close()
	orig := spTokenURL
	spTokenURL = ts.URL
	t.Cleanup(func() { spTokenURL = orig })

	_, err := postSharePointToken(context.Background(), "work", spTokenURL, url.Values{})
	if !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("got %v, want ErrInvalidGrant", err)
	}
	if !strings.Contains(err.Error(), "--profile work") {
		t.Errorf("error should name the profile: %v", err)
	}
}

func TestGetToken_CacheHit_NoNetworkCall(t *testing.T) {
	tm := NewTokenManager("__noprofile__")
	// Pre-populate the cache with a valid token.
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
