package blobcache

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Office documents (.pptx, .docx, .xlsx) are not in knownExts so Has() must
// fall back to a directory scan to discover them. Without the fallback, a
// cached SharePoint download would re-fetch on every read.
func TestHas_OfficeExtension_FallbackScan(t *testing.T) {
	c := openTestCache(t)
	data := []byte("PK\x03\x04 fake pptx")
	path, err := c.Put("a1b2c3d4", ".pptx", data)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	got := c.Has("a1b2c3d4")
	if got != path {
		t.Errorf("Has miss with fallback scan: got %q, want %q", got, path)
	}
	body, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(body, data) {
		t.Errorf("data mismatch")
	}
}

func TestHas_NoMatch_ReturnsEmpty(t *testing.T) {
	c := openTestCache(t)
	// Create the shard directory but no matching file.
	if err := os.MkdirAll(filepath.Join(c.root, "a1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := c.Has("a1b2c3d4"); got != "" {
		t.Errorf("expected empty for missing key, got %q", got)
	}
}

func TestHas_PrefixOnlyMatchIgnored(t *testing.T) {
	// Different keys must never collide via prefix match.
	c := openTestCache(t)
	if _, err := c.Put("a1b2c3d4", ".pptx", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := c.Has("a1b2c3d5"); got != "" {
		t.Errorf("Has with non-matching key returned %q", got)
	}
}
