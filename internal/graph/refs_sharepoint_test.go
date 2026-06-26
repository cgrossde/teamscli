package graph

import "testing"

func TestParseRef_SharePointURL_PersonalSite(t *testing.T) {
	// Synthetic sharing-link URL in the -my (OneDrive for Business) form.
	url := "https://contoso-my.sharepoint.com/:p:/p/alice/AAABBBCCC123?email=bob%40contoso.com&e=TESTTOKEN"
	ref, err := ParseRef(url, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Kind != RefSharePoint {
		t.Errorf("expected RefSharePoint, got %v", ref.Kind)
	}
	if ref.URL != url {
		t.Errorf("expected URL preserved verbatim, got %q", ref.URL)
	}
}

func TestParseRef_SharePointURL_TeamSite(t *testing.T) {
	url := "https://contoso.sharepoint.com/sites/Project/Shared%20Documents/Plan.docx"
	ref, err := ParseRef(url, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Kind != RefSharePoint {
		t.Errorf("expected RefSharePoint, got %v", ref.Kind)
	}
}

func TestParseRef_SharePointURL_CaseInsensitiveHost(t *testing.T) {
	url := "https://Contoso.SharePoint.COM/sites/proj/file.pdf"
	ref, err := ParseRef(url, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Kind != RefSharePoint {
		t.Errorf("expected RefSharePoint, got %v", ref.Kind)
	}
}

func TestParseRef_NonSharePointHTTPSStillRoutesToDeeplink(t *testing.T) {
	// A non-SharePoint URL must hit the existing deeplink router; the test
	// confirms we did not over-capture in the SharePoint branch.
	_, err := ParseRef("https://example.com/foo", nil)
	if err == nil {
		t.Fatal("expected error for unknown deeplink, got nil")
	}
}

func TestRefString_SharePointEchoesURL(t *testing.T) {
	r := Ref{Kind: RefSharePoint, URL: "https://contoso.sharepoint.com/sites/x/y.pdf"}
	if got := r.String(); got != r.URL {
		t.Errorf("expected URL echoed, got %q", got)
	}
}
