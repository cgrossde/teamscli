package planea

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExtractInlineImageURLs(t *testing.T) {
	html := `<p>hello <img src="https://amer.ng.msg.teams.microsoft.com/v1/objects/0-weu-d1-abc/views/imgo" /> world</p>
	<img src="https://other.com/img.png" />
	<img src="https://eu-prod.asyncgw.api.asm.skype.com/v1/objects/xyz123/views/imgt" />`

	got := ExtractInlineImageURLs(html)
	if len(got) != 1 {
		t.Fatalf("expected 1 ASM URL, got %d: %v", len(got), got)
	}
	if !strings.Contains(got[0], "api.asm.skype.com") {
		t.Errorf("unexpected URL: %s", got[0])
	}
}

func TestExtractInlineImageURLs_Dedup(t *testing.T) {
	html := `<img src="https://api.asm.skype.com/v1/objects/abc/views/imgo" /><img src="https://api.asm.skype.com/v1/objects/abc/views/imgo" />`
	got := ExtractInlineImageURLs(html)
	if len(got) != 1 {
		t.Fatalf("expected 1 (deduped), got %d", len(got))
	}
}

func TestInlineImageObjectID(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://api.asm.skype.com/v1/objects/0-weu-d1-ABCDEF/views/imgo", "0-weu-d1-ABCDEF"},
		{"https://amer.ng.msg.teams.microsoft.com/v1/objects/myObjID/views/imgt", "myObjID"},
		{"https://example.com/something-else", ""},
		{"https://api.asm.skype.com/v1/objects/onlyobj", "onlyobj"},
	}
	for _, tc := range tests {
		got := InlineImageObjectID(tc.url)
		if got != tc.want {
			t.Errorf("InlineImageObjectID(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestRewriteInlineImageTags(t *testing.T) {
	html := `hello <img src="https://api.asm.skype.com/v1/objects/abc/views/imgo" /> world <img src="https://api.asm.skype.com/v1/objects/def/views/imgo" />`
	replacements := map[string]string{
		"https://api.asm.skype.com/v1/objects/abc/views/imgo": "[image.png → teamscli read blob:a1b2c3d4]",
	}
	got := RewriteInlineImageTags(html, replacements)
	if !strings.Contains(got, "[image.png → teamscli read blob:a1b2c3d4]") {
		t.Error("expected replacement for abc URL")
	}
	// def URL should remain unchanged as original img tag
	if !strings.Contains(got, `src="https://api.asm.skype.com/v1/objects/def/views/imgo"`) {
		t.Error("def URL should remain as original img tag")
	}
}

func TestFetchInlineImage_HappyPath(t *testing.T) {
	imgData := []byte("\x89PNG\r\n\x1a\n fake png data")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify auth header present
		if r.Header.Get("Authentication") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		w.Write(imgData)
	}))
	defer ts.Close()

	// Inject a pre-made token directly (same package, can access unexported fields).
	stm := &SkypeTokenManager{tok: "testtoken", exp: time.Now().Add(24 * time.Hour)}
	data, ext, err := FetchInlineImage(context.Background(), stm, ts.URL+"/img")
	if err != nil {
		t.Fatalf("FetchInlineImage: %v", err)
	}
	if ext != ".png" {
		t.Errorf("ext: got %q, want \".png\"", ext)
	}
	if len(data) != len(imgData) {
		t.Errorf("data length: got %d, want %d", len(data), len(imgData))
	}
}

func TestFetchInlineImage_401(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("Unauthorized"))
	}))
	defer ts.Close()

	stm := &SkypeTokenManager{tok: "testtoken", exp: time.Now().Add(24 * time.Hour)}
	_, _, err := FetchInlineImage(context.Background(), stm, ts.URL+"/img")
	if err == nil {
		t.Fatal("expected error for 401")
	}
	he, ok := err.(*HTTPError)
	if !ok || he.StatusCode != 401 {
		t.Errorf("expected *HTTPError with 401, got %T: %v", err, err)
	}
}

func TestIsHostedContent(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"https://graph.microsoft.com/v1.0/chats/x/messages/y/hostedContents/abc=/$value", true},
		{"https://api.asm.skype.com/v1/objects/ABC/views/imgo", false},
		{"https://eu-api.asm.skype.com/v1/objects/ABC/views/imgo", false},
		{"https://example.com/image.png", false},
	}
	for _, tc := range tests {
		got := IsHostedContent(tc.url)
		if got != tc.want {
			t.Errorf("IsHostedContent(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestHostedContentObjectID_RealURL(t *testing.T) {
	// Real URL from a Teams message, base64 encodes: id=x_0-weu-d19-454a40308ce23e9aa4eccebb8202a214,...
	url := "https://graph.microsoft.com/v1.0/chats/19:abc@thread/messages/123/hostedContents/aWQ9eF8wLXdldS1kMTktNDU0YTQwMzA4Y2UyM2U5YWE0ZWNjZWJiODIwMmEyMTQsdHlwZT0xLHVybD1odHRwczovL2V1LWFwaS5hc20uc2t5cGUuY29tL3YxL29iamVjdHMvMC13ZXUtZDE5LTQ1NGE0MDMwOGNlMjNlOWFhNGVjY2ViYjgyMDJhMjE0L3ZpZXdzL2ltZ28=/$value"
	got := HostedContentObjectID(url)
	want := "0-weu-d19-454a40308ce23e9aa4eccebb8202a214"
	if got != want {
		t.Errorf("HostedContentObjectID = %q, want %q", got, want)
	}
}

func TestHostedContentObjectID_Empty(t *testing.T) {
	got := HostedContentObjectID("https://api.asm.skype.com/v1/objects/ABC/views/imgo")
	if got != "" {
		t.Errorf("expected empty for non-hostedContents URL, got %q", got)
	}
}

func TestInlineImageObjectID_HostedContent(t *testing.T) {
	// InlineImageObjectID should delegate to HostedContentObjectID for hosted URLs.
	url := "https://graph.microsoft.com/v1.0/chats/19:abc@thread/messages/123/hostedContents/aWQ9eF8wLXdldS1kMTktNDU0YTQwMzA4Y2UyM2U5YWE0ZWNjZWJiODIwMmEyMTQsdHlwZT0xLHVybD1odHRwczovL2V1LWFwaS5hc20uc2t5cGUuY29tL3YxL29iamVjdHMvMC13ZXUtZDE5LTQ1NGE0MDMwOGNlMjNlOWFhNGVjY2ViYjgyMDJhMjE0L3ZpZXdzL2ltZ28=/$value"
	got := InlineImageObjectID(url)
	if got == "" {
		t.Error("expected non-empty object ID for hosted content URL")
	}
	// Must match the asm object ID embedded in the base64.
	want := "0-weu-d19-454a40308ce23e9aa4eccebb8202a214"
	if got != want {
		t.Errorf("InlineImageObjectID = %q, want %q", got, want)
	}
}

func TestExtractInlineImageURLs_HostedContent(t *testing.T) {
	// The new regex must match graph.microsoft.com hostedContents <img> tags.
	html := `<p><img src="https://graph.microsoft.com/v1.0/chats/19:x@thread/messages/123/hostedContents/aWQ9eA==/$value" width="300" /></p>`
	got := ExtractInlineImageURLs(html)
	if len(got) != 1 {
		t.Fatalf("expected 1 hostedContents URL, got %d: %v", len(got), got)
	}
	if !strings.Contains(got[0], "hostedContents") {
		t.Errorf("expected hostedContents URL, got %q", got[0])
	}
}

func TestExtractInlineImageURLs_BothTypes(t *testing.T) {
	// Both asm.skype.com and hostedContents in same body — both extracted.
	html := `
	<img src="https://api.asm.skype.com/v1/objects/ABC/views/imgo" />
	<img src="https://graph.microsoft.com/v1.0/chats/x/messages/y/hostedContents/aWQ9eA==/$value" />`
	got := ExtractInlineImageURLs(html)
	if len(got) != 2 {
		t.Fatalf("expected 2 URLs, got %d: %v", len(got), got)
	}
}
