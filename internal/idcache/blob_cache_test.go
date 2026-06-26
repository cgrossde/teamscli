package idcache

import (
	"testing"
)

func TestUpsertBlob_RoundTrip(t *testing.T) {
	c := openTestCache(t)

	meta := BlobMeta{
		ShortID: "a1b2c3d4",
		Source:  "image",
		URL:     "https://api.asm.skype.com/v1/objects/objABC/views/imgo",
		Name:    "",
	}
	if id := c.UpsertBlob(meta); id != "a1b2c3d4" {
		t.Errorf("UpsertBlob returned %q, want %q", id, "a1b2c3d4")
	}

	got, err := c.ResolveBlob("a1b2c3d4")
	if err != nil {
		t.Fatalf("ResolveBlob: %v", err)
	}
	if got.ShortID != meta.ShortID {
		t.Errorf("ShortID: got %q, want %q", got.ShortID, meta.ShortID)
	}
	if got.Source != meta.Source {
		t.Errorf("Source: got %q, want %q", got.Source, meta.Source)
	}
	if got.URL != meta.URL {
		t.Errorf("URL: got %q, want %q", got.URL, meta.URL)
	}
	if got.Name != meta.Name {
		t.Errorf("Name: got %q, want %q", got.Name, meta.Name)
	}
}

func TestUpsertBlob_Attachment(t *testing.T) {
	c := openTestCache(t)

	meta := BlobMeta{
		ShortID: "deadbeef",
		Source:  "attachment",
		URL:     "https://contoso.sharepoint.com/sites/proj/Proposal.pdf",
		Name:    "Proposal.pdf",
	}
	c.UpsertBlob(meta)

	got, err := c.ResolveBlob("deadbeef")
	if err != nil {
		t.Fatalf("ResolveBlob: %v", err)
	}
	if got.Name != "Proposal.pdf" {
		t.Errorf("Name: got %q, want %q", got.Name, "Proposal.pdf")
	}
}

func TestResolveBlob_NotFound(t *testing.T) {
	c := openTestCache(t)

	_, err := c.ResolveBlob("00000000")
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestUpsertBlob_Upsert_Refreshes(t *testing.T) {
	c := openTestCache(t)

	meta := BlobMeta{ShortID: "cafebabe", Source: "image", URL: "https://api.asm.skype.com/v1/objects/x/views/imgo"}
	c.UpsertBlob(meta)

	// Upsert again with updated URL — should overwrite.
	meta.URL = "https://api.asm.skype.com/v1/objects/y/views/imgo"
	c.UpsertBlob(meta)

	got, err := c.ResolveBlob("cafebabe")
	if err != nil {
		t.Fatalf("ResolveBlob: %v", err)
	}
	if got.URL != meta.URL {
		t.Errorf("URL after upsert: got %q, want %q", got.URL, meta.URL)
	}
}
