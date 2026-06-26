package cmd

import (
	"strings"
	"testing"

	"github.com/cgrossde/teamscli/internal/graph"
)

// ---------------------------------------------------------------------------
// identifyMessageBlobs
// ---------------------------------------------------------------------------

func TestIdentifyMessageBlobs_NoImages(t *testing.T) {
	m := graph.ChatMessage{
		Body: graph.MessageBody{ContentType: "text", Content: "hello world"},
	}
	blobs, override := identifyMessageBlobs(nil, m)
	if len(blobs) != 0 {
		t.Errorf("expected 0 blobs, got %d", len(blobs))
	}
	if override != "" {
		t.Errorf("expected empty override, got %q", override)
	}
}

func TestIdentifyMessageBlobs_InlineImage(t *testing.T) {
	m := graph.ChatMessage{
		Body: graph.MessageBody{
			ContentType: "html",
			Content:     `<p>look <img src="https://api.asm.skype.com/v1/objects/0-weu-OBJ123/views/imgo" /> here</p>`,
		},
	}
	blobs, override := identifyMessageBlobs(nil, m)
	if len(blobs) != 1 {
		t.Fatalf("expected 1 blob, got %d", len(blobs))
	}
	if blobs[0].Source != "image" {
		t.Errorf("Source = %q, want \"image\"", blobs[0].Source)
	}
	if blobs[0].ID == "" {
		t.Error("blob ID must not be empty")
	}
	if len(blobs[0].ID) != 8 {
		t.Errorf("blob ID length = %d, want 8", len(blobs[0].ID))
	}
	// bodyOverride must contain the placeholder instead of the img tag.
	if !strings.Contains(override, "→ teamscli read blob:"+blobs[0].ID) {
		t.Errorf("override missing blob hint; override = %q", override)
	}
	if strings.Contains(override, "<img") {
		t.Errorf("override still contains <img> tag; override = %q", override)
	}
}

func TestIdentifyMessageBlobs_InlineImage_Deterministic(t *testing.T) {
	// Same URL → same blob ID across two calls.
	m := graph.ChatMessage{
		Body: graph.MessageBody{
			ContentType: "html",
			Content:     `<img src="https://api.asm.skype.com/v1/objects/STABLE-OBJ/views/imgo" />`,
		},
	}
	blobs1, _ := identifyMessageBlobs(nil, m)
	blobs2, _ := identifyMessageBlobs(nil, m)
	if len(blobs1) != 1 || len(blobs2) != 1 {
		t.Fatalf("expected 1 blob each call, got %d and %d", len(blobs1), len(blobs2))
	}
	if blobs1[0].ID != blobs2[0].ID {
		t.Errorf("non-deterministic blob ID: %q vs %q", blobs1[0].ID, blobs2[0].ID)
	}
}

func TestIdentifyMessageBlobs_SharePointAttachment(t *testing.T) {
	m := graph.ChatMessage{
		Body: graph.MessageBody{ContentType: "text", Content: "see attached"},
		Attachments: []graph.Attachment{
			{
				ID:          "att1",
				ContentType: "reference",
				ContentURL:  "https://contoso.sharepoint.com/sites/proj/Proposal.pdf",
				Name:        "Proposal.pdf",
			},
		},
	}
	blobs, override := identifyMessageBlobs(nil, m)
	if len(blobs) != 1 {
		t.Fatalf("expected 1 blob, got %d", len(blobs))
	}
	if blobs[0].Source != "attachment" {
		t.Errorf("Source = %q, want \"attachment\"", blobs[0].Source)
	}
	if blobs[0].Name != "Proposal.pdf" {
		t.Errorf("Name = %q, want \"Proposal.pdf\"", blobs[0].Name)
	}
	if override != "" {
		t.Errorf("expected no bodyOverride for text message, got %q", override)
	}
}

func TestIdentifyMessageBlobs_NonSharePointAttachment_Ignored(t *testing.T) {
	m := graph.ChatMessage{
		Body: graph.MessageBody{ContentType: "text", Content: "check this"},
		Attachments: []graph.Attachment{
			{
				ID:          "card1",
				ContentType: "application/vnd.microsoft.card.adaptive",
				ContentURL:  "",
				Name:        "Card",
			},
			{
				ID:          "ref1",
				ContentType: "reference",
				ContentURL:  "https://example.com/file.pdf", // not sharepoint
				Name:        "file.pdf",
			},
		},
	}
	blobs, _ := identifyMessageBlobs(nil, m)
	if len(blobs) != 0 {
		t.Errorf("expected 0 fetchable blobs, got %d", len(blobs))
	}
}

func TestIdentifyMessageBlobs_WithCache(t *testing.T) {
	// Verify UpsertBlob is called (no panic, no error) when cache is non-nil.
	// Use an in-memory test cache via the idcache package internal openTestCache-like approach:
	// we can't call openTestCache here (different package), so we just pass nil and verify
	// the nil-cache path also works (already covered above). This test verifies the cache
	// path does not panic by constructing a temp-file-based cache.
	//
	// Since openTestCache is unexported and lives in the idcache package, we use
	// idcache.Open with a temp dir profile to get a real cache.
	// Not feasible without OS filesystem side effects — skip here; covered by idcache tests.
	t.Skip("cache path covered by internal/idcache/blob_cache_test.go")
}

// ---------------------------------------------------------------------------
// imageDisplayName
// ---------------------------------------------------------------------------

func TestImageDisplayName_QueryParam(t *testing.T) {
	url := "https://api.asm.skype.com/v1/objects/ABC/views/imgo?filename=screenshot.png"
	got := imageDisplayName(url, "ABC")
	if got != "screenshot.png" {
		t.Errorf("got %q, want \"screenshot.png\"", got)
	}
}

func TestImageDisplayName_NameParam(t *testing.T) {
	url := "https://api.asm.skype.com/v1/objects/ABC/views/imgo?name=photo.jpg"
	got := imageDisplayName(url, "ABC")
	if got != "photo.jpg" {
		t.Errorf("got %q, want \"photo.jpg\"", got)
	}
}

func TestImageDisplayName_Fallback(t *testing.T) {
	url := "https://api.asm.skype.com/v1/objects/ABCDEF12/views/imgo"
	got := imageDisplayName(url, "ABCDEF12")
	if !strings.HasPrefix(got, "image-") {
		t.Errorf("expected fallback starting with \"image-\", got %q", got)
	}
	if !strings.HasSuffix(got, ".png") {
		t.Errorf("expected fallback ending with \".png\", got %q", got)
	}
}

func TestImageDisplayName_TruncatesLong(t *testing.T) {
	url := "https://api.asm.skype.com/v1/objects/X/views/imgo?filename=averylongfilenamethatexceedsthirtytwocharacters.png"
	got := imageDisplayName(url, "X")
	if len(got) > 32 {
		t.Errorf("displayName length %d > 32", len(got))
	}
}

// ---------------------------------------------------------------------------
// buildAttBlobIDs
// ---------------------------------------------------------------------------

func TestBuildAttBlobIDs_MapsCorrectly(t *testing.T) {
	m := graph.ChatMessage{
		Attachments: []graph.Attachment{
			{ContentURL: "https://contoso.sharepoint.com/a.pdf", Name: "a.pdf"},
			{ContentURL: "", Name: "card"},
			{ContentURL: "https://contoso.sharepoint.com/b.pdf", Name: "b.pdf"},
		},
	}
	blobs := []graph.MessageBlob{
		{Source: "attachment", ID: "aaaabbbb", URL: "https://contoso.sharepoint.com/a.pdf"},
		{Source: "attachment", ID: "ccccdddd", URL: "https://contoso.sharepoint.com/b.pdf"},
	}
	ids := buildAttBlobIDs(m, blobs)
	if len(ids) != 3 {
		t.Fatalf("expected 3 attBlobIDs, got %d", len(ids))
	}
	if ids[0] != "aaaabbbb" {
		t.Errorf("[0] = %q, want \"aaaabbbb\"", ids[0])
	}
	if ids[1] != "" {
		t.Errorf("[1] = %q, want \"\" (no contentURL)", ids[1])
	}
	if ids[2] != "ccccdddd" {
		t.Errorf("[2] = %q, want \"ccccdddd\"", ids[2])
	}
}
