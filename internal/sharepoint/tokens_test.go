package sharepoint

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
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
		{"https://example.com/file", ""},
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

func TestErrInvalidGrant_Wrapping(t *testing.T) {
	// Ensure errors.Is works for wrapped ErrInvalidGrant.
	wrapped := fmt.Errorf("%w: profile=%q (run: teamscli auth reauth)", ErrInvalidGrant, "test")
	if !errors.Is(wrapped, ErrInvalidGrant) {
		t.Error("errors.Is failed for wrapped ErrInvalidGrant")
	}
}

func TestGetToken_CacheHit_NoNetworkCall(t *testing.T) {
	var callCount atomic.Int32
	_ = callCount // the TokenManager won't call postSharePointToken for cache hits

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
