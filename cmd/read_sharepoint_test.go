package cmd

import "testing"

func TestCanonicalSharePointURL_StripsRecipientNonce(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "drops email and e",
			in:   "https://contoso-my.sharepoint.com/:p:/p/u/IQC_xyz?email=alice%40contoso.com&e=ABCDEF",
			want: "https://contoso-my.sharepoint.com/:p:/p/u/IQC_xyz",
		},
		{
			name: "drops embed and web",
			in:   "https://contoso.sharepoint.com/sites/x/Plan.docx?web=1&Embed=1",
			want: "https://contoso.sharepoint.com/sites/x/Plan.docx",
		},
		{
			name: "drops fragment",
			in:   "https://contoso.sharepoint.com/sites/x/Plan.docx#section-1",
			want: "https://contoso.sharepoint.com/sites/x/Plan.docx",
		},
		{
			name: "preserves unknown query params",
			in:   "https://contoso.sharepoint.com/sites/x/Plan.docx?download=1",
			want: "https://contoso.sharepoint.com/sites/x/Plan.docx?download=1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := canonicalSharePointURL(tc.in)
			if got != tc.want {
				t.Errorf("canonicalSharePointURL(%q)\n  got:  %q\n  want: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCanonicalSharePointURL_StableHashAcrossRecipients(t *testing.T) {
	a := "https://contoso-my.sharepoint.com/:p:/p/u/IQC_xyz?email=alice%40contoso.com&e=AAA"
	b := "https://contoso-my.sharepoint.com/:p:/p/u/IQC_xyz?email=bob%40contoso.com&e=BBB"
	if canonicalSharePointURL(a) != canonicalSharePointURL(b) {
		t.Errorf("canonical URLs must match across recipient hints:\n  a=%q\n  b=%q",
			canonicalSharePointURL(a), canonicalSharePointURL(b))
	}
}
