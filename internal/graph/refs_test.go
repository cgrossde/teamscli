package graph

import (
	"testing"
)

// ---------------------------------------------------------------------------
// mail: and thread: ref parsing
// ---------------------------------------------------------------------------

func TestParseRef_MailShortID_CacheNil(t *testing.T) {
	// With nil cache, a short ID cannot be resolved — ParseRef returns an error.
	_, err := ParseRef("mail:a1b2c3d4", nil)
	if err == nil {
		t.Fatal("expected error for unresolvable short mail ID with nil cache")
	}
}

func TestParseRef_MailNativeID(t *testing.T) {
	// A native Exchange item ID (longer than 8 hex chars) passes through unchanged.
	// This one is not hex-only, so IsShortID returns false.
	nativeID := "AAMkAGM0ZjI2NWZhLWM4NzctNGI4Zi1hMjk2LTg5ZWE2NDQ0ZGY4NQBGAAAAAAA"
	ref, err := ParseRef("mail:"+nativeID, nil)
	if err != nil {
		t.Fatalf("unexpected error for native mail ID: %v", err)
	}
	if ref.Kind != RefMail {
		t.Errorf("expected RefMail, got %v", ref.Kind)
	}
	if ref.MailID != nativeID {
		t.Errorf("expected MailID=%q, got %q", nativeID, ref.MailID)
	}
}

func TestParseRef_MailEmptyID(t *testing.T) {
	_, err := ParseRef("mail:", nil)
	if err == nil {
		t.Fatal("expected error for empty mail ID")
	}
}

func TestParseRef_ThreadNativeID(t *testing.T) {
	convID := "AAQkAGM0ZjI2NWZhLWM4NzctNGI4Zi1hMjk2LTg5ZWE2NDQ0ZGY4NQAQAAAAAA"
	ref, err := ParseRef("thread:"+convID, nil)
	if err != nil {
		t.Fatalf("unexpected error for native thread ID: %v", err)
	}
	if ref.Kind != RefMailThread {
		t.Errorf("expected RefMailThread, got %v", ref.Kind)
	}
	if ref.ThreadID != convID {
		t.Errorf("expected ThreadID=%q, got %q", convID, ref.ThreadID)
	}
}

func TestParseRef_ThreadEmptyID(t *testing.T) {
	_, err := ParseRef("thread:", nil)
	if err == nil {
		t.Fatal("expected error for empty thread ID")
	}
}

func TestParseRef_ThreadShortID_CacheNil(t *testing.T) {
	_, err := ParseRef("thread:5c8e9f02", nil)
	if err == nil {
		t.Fatal("expected error for unresolvable short thread ID with nil cache")
	}
}

// ---------------------------------------------------------------------------
// Outlook Web deeplink
// ---------------------------------------------------------------------------

func TestParseRef_OutlookDeeplink(t *testing.T) {
	// A plain (non-encoded) native ID in the URL path.
	nativeID := "AAMkAGM0ZjI2NWZhLWM4NzctNGI4Zi1hMjk2"
	url := "https://outlook.office.com/mail/inbox/id/" + nativeID
	ref, err := ParseRef(url, nil)
	if err != nil {
		t.Fatalf("unexpected error for Outlook deeplink: %v", err)
	}
	if ref.Kind != RefMail {
		t.Errorf("expected RefMail, got %v", ref.Kind)
	}
	if ref.MailID != nativeID {
		t.Errorf("expected MailID=%q, got %q", nativeID, ref.MailID)
	}
}

func TestParseRef_OutlookDeeplinkURLEncoded(t *testing.T) {
	// An Exchange ID has no special URL chars, but test the unescaping path.
	encoded := "AAMkAGM0ZjI2NWZhLWM4NzctNGI4Zi1h"
	url := "https://outlook.office.com/mail/inbox/id/" + encoded
	ref, err := ParseRef(url, nil)
	if err != nil {
		t.Fatalf("unexpected error for encoded Outlook deeplink: %v", err)
	}
	if ref.Kind != RefMail {
		t.Errorf("expected RefMail, got %v", ref.Kind)
	}
}

// ---------------------------------------------------------------------------
// String() round-trip
// ---------------------------------------------------------------------------

func TestRefString_Mail(t *testing.T) {
	r := Ref{Kind: RefMail, MailID: "someNativeID"}
	got := r.String()
	want := "mail:someNativeID"
	if got != want {
		t.Errorf("String() = %q; want %q", got, want)
	}
}

func TestRefString_MailThread(t *testing.T) {
	r := Ref{Kind: RefMailThread, ThreadID: "someConvID"}
	got := r.String()
	want := "thread:someConvID"
	if got != want {
		t.Errorf("String() = %q; want %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// Unrecognised refs still fail
// ---------------------------------------------------------------------------

func TestParseRef_UnrecognisedPrefix(t *testing.T) {
	_, err := ParseRef("bogus:123", nil)
	if err == nil {
		t.Fatal("expected error for bogus ref prefix")
	}
}

// ---------------------------------------------------------------------------
// blob: ref parsing
// ---------------------------------------------------------------------------

func TestParseRef_Blob_Valid(t *testing.T) {
	r, err := ParseRef("blob:a1b2c3d4", nil)
	if err != nil {
		t.Fatalf("ParseRef: %v", err)
	}
	if r.Kind != RefBlob {
		t.Errorf("Kind = %v; want RefBlob", r.Kind)
	}
	if r.BlobID != "a1b2c3d4" {
		t.Errorf("BlobID = %q; want \"a1b2c3d4\"", r.BlobID)
	}
}

func TestParseRef_Blob_MissingID(t *testing.T) {
	_, err := ParseRef("blob:", nil)
	if err == nil {
		t.Fatal("expected error for blob: with no ID")
	}
}

func TestParseRef_Blob_NotHex(t *testing.T) {
	_, err := ParseRef("blob:nothexxx", nil)
	if err == nil {
		t.Fatal("expected error for non-hex blob ID")
	}
}

func TestParseRef_Blob_UppercaseRejected(t *testing.T) {
	_, err := ParseRef("blob:A1B2C3D4", nil)
	if err == nil {
		t.Fatal("expected error: blob IDs must be lowercase hex")
	}
}

func TestRefString_Blob(t *testing.T) {
	r := Ref{Kind: RefBlob, BlobID: "deadbeef"}
	got := r.String()
	want := "blob:deadbeef"
	if got != want {
		t.Errorf("String() = %q; want %q", got, want)
	}
}
