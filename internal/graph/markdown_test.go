package graph

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// cleanMarkdown
// ---------------------------------------------------------------------------

func TestCleanMarkdown_TrimsTrailingWhitespace(t *testing.T) {
	in := "hello   \nworld  \n"
	got := cleanMarkdown(in)
	for _, line := range strings.Split(got, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Errorf("trailing whitespace on line %q", line)
		}
	}
}

func TestCleanMarkdown_DecodesHTMLEntities(t *testing.T) {
	// Outlook reply headers use HTML-encoded angle brackets in plain text.
	in := "**From:** Jones, Bob &lt;bob.jones@contoso.com&gt;\n**To:** Smith, Alice &lt;alice.smith@contoso.com&gt;\n&amp; others"
	got := cleanMarkdown(in)
	if strings.Contains(got, "&lt;") || strings.Contains(got, "&gt;") || strings.Contains(got, "&amp;") {
		t.Errorf("expected HTML entities decoded; got:\n%q", got)
	}
	if !strings.Contains(got, "<bob.jones@contoso.com>") {
		t.Errorf("expected decoded angle bracket email; got:\n%q", got)
	}
	if !strings.Contains(got, "& others") {
		t.Errorf("expected decoded &amp;; got:\n%q", got)
	}
}

func TestCleanMarkdown_CollapsesBlankLines(t *testing.T) {
	// 5 newlines = 4 blank lines — should collapse so no run of 4+ newlines remains.
	in := "a\n\n\n\n\nb"
	got := cleanMarkdown(in)
	if strings.Contains(got, "\n\n\n\n") {
		t.Errorf("expected at most 2 consecutive blank lines; got:\n%q", got)
	}
	if !strings.Contains(got, "a") || !strings.Contains(got, "b") {
		t.Errorf("expected both 'a' and 'b' in output; got:\n%q", got)
	}
}

func TestCleanMarkdown_RemovesCIDImages(t *testing.T) {
	in := "Before\n![](cid:image001.png@01ABC.DEF)\nAfter"
	got := cleanMarkdown(in)
	if strings.Contains(got, "cid:") {
		t.Errorf("expected CID image to be removed; got:\n%q", got)
	}
	if !strings.Contains(got, "Before") || !strings.Contains(got, "After") {
		t.Errorf("expected surrounding content preserved; got:\n%q", got)
	}
}

func TestCleanMarkdown_PreservesNormalImages(t *testing.T) {
	in := "![alt text](https://example.com/img.png)"
	got := cleanMarkdown(in)
	if !strings.Contains(got, "https://example.com/img.png") {
		t.Errorf("expected normal image to be preserved; got:\n%q", got)
	}
}

// ---------------------------------------------------------------------------
// HTMLToMarkdown
// ---------------------------------------------------------------------------

func TestHTMLToMarkdown_PlainParagraph(t *testing.T) {
	html := "<p>Hello, world!</p>"
	got := HTMLToMarkdown(html)
	if !strings.Contains(got, "Hello, world!") {
		t.Errorf("expected 'Hello, world!' in output; got:\n%q", got)
	}
}

func TestHTMLToMarkdown_Bold(t *testing.T) {
	html := "<p><strong>Bold text</strong></p>"
	got := HTMLToMarkdown(html)
	if !strings.Contains(got, "Bold text") {
		t.Errorf("expected 'Bold text' in output; got:\n%q", got)
	}
}

func TestHTMLToMarkdown_StripsStyleTag(t *testing.T) {
	html := "<html><head><style>body { color: red; }</style></head><body><p>Content</p></body></html>"
	got := HTMLToMarkdown(html)
	if strings.Contains(got, "color: red") {
		t.Errorf("expected style contents to be stripped; got:\n%q", got)
	}
	if !strings.Contains(got, "Content") {
		t.Errorf("expected body content preserved; got:\n%q", got)
	}
}

func TestHTMLToMarkdown_StripsOPTag(t *testing.T) {
	html := "<p>Hello <o:p></o:p></p>"
	got := HTMLToMarkdown(html)
	if strings.Contains(got, "o:p") {
		t.Errorf("expected o:p tag removed; got:\n%q", got)
	}
}

func TestHTMLToMarkdown_Table(t *testing.T) {
	// Inline HTML (no whitespace text nodes between tags) ensures the table
	// plugin doesn't fall back due to cell newlines.
	html := `<table><thead><tr><th>Header A</th><th>Header B</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table>`
	got := HTMLToMarkdown(html)
	// Table plugin should produce pipe-separated markdown table.
	if !strings.Contains(got, "|") {
		t.Errorf("expected markdown table with | separators; got:\n%q", got)
	}
	if !strings.Contains(got, "Header A") || !strings.Contains(got, "Header B") {
		t.Errorf("expected table header content; got:\n%q", got)
	}
}

func TestHTMLToMarkdown_OutlookQuotedReply(t *testing.T) {
	html := `<p>My reply here.</p><div><p>From: Alice</p><p>Original message body.</p></div>`
	got := HTMLToMarkdown(html)
	if !strings.Contains(got, "My reply here") {
		t.Errorf("expected reply content in output; got:\n%q", got)
	}
}

func TestHTMLToMarkdown_MarketingTemplateWithCID(t *testing.T) {
	html := `<html><body><p>Special offer!</p><p>Click here to unsubscribe.</p></body></html>`
	got := HTMLToMarkdown(html)
	if !strings.Contains(got, "Special offer") {
		t.Errorf("expected text content preserved; got:\n%q", got)
	}
}

// ---------------------------------------------------------------------------
// stripQuotedReplies
// ---------------------------------------------------------------------------

func TestStripQuotedReplies_FromMarker(t *testing.T) {
	body := "Thanks!\n\nFrom: Alice <alice@example.com>\nSubject: Re: Foo\nOriginal message."
	got := stripQuotedReplies(body)
	if strings.Contains(got, "Original message") {
		t.Errorf("expected quoted section stripped; got:\n%q", got)
	}
	if !strings.Contains(got, "Thanks!") {
		t.Errorf("expected new content preserved; got:\n%q", got)
	}
}

func TestStripQuotedReplies_BoldFromMarker(t *testing.T) {
	// Outlook reply header after HTML→Markdown conversion uses **From:** bold syntax.
	body := "Approved 😊\n\n**From:** Jones, Bob <bob.jones@contoso.com>\n**Date:** Monday, June 1\n**To:** Smith, Alice\n\nOriginal message content."
	got := stripQuotedReplies(body)
	if strings.Contains(got, "Original message content") {
		t.Errorf("expected bold **From:** section stripped; got:\n%q", got)
	}
	if !strings.Contains(got, "Approved") {
		t.Errorf("expected reply content preserved; got:\n%q", got)
	}
}

func TestStripQuotedReplies_OnWroteMarker(t *testing.T) {
	body := "Approved!\n\nOn Mon, Jun 1, 2026 at 10:00 AM Alice <alice@example.com> wrote:\n> Original content here."
	got := stripQuotedReplies(body)
	if strings.Contains(got, "Original content here") {
		t.Errorf("expected 'On … wrote:' section stripped; got:\n%q", got)
	}
	if !strings.Contains(got, "Approved!") {
		t.Errorf("expected reply content preserved; got:\n%q", got)
	}
}

func TestStripQuotedReplies_OriginalMessageMarker(t *testing.T) {
	body := "LGTM\n\n----- Original Message -----\nFrom: Bob\nSent: yesterday\nContent."
	got := stripQuotedReplies(body)
	if strings.Contains(got, "Original Message") {
		t.Errorf("expected Original Message section stripped; got:\n%q", got)
	}
	if !strings.Contains(got, "LGTM") {
		t.Errorf("expected reply content preserved; got:\n%q", got)
	}
}

func TestStripQuotedReplies_OutlookHRule(t *testing.T) {
	body := "Sounds good.\n\n________________________________\nFrom: Carol\nSent: Tuesday"
	got := stripQuotedReplies(body)
	if strings.Contains(got, "From: Carol") {
		t.Errorf("expected Outlook HR section stripped; got:\n%q", got)
	}
	if !strings.Contains(got, "Sounds good") {
		t.Errorf("expected reply content preserved; got:\n%q", got)
	}
}

func TestStripQuotedReplies_NoMarker(t *testing.T) {
	body := "Just a message with no quoted reply."
	got := stripQuotedReplies(body)
	if got != body {
		t.Errorf("expected body unchanged when no marker; got:\n%q", got)
	}
}

func TestStripQuotedReplies_EmptyBody(t *testing.T) {
	got := stripQuotedReplies("")
	if got != "" {
		t.Errorf("expected empty string for empty input; got %q", got)
	}
}

func TestStripQuotedReplies_CaseInsensitive(t *testing.T) {
	body := "OK\n\nfrom: dave@example.com\nQuoted text."
	got := stripQuotedReplies(body)
	if strings.Contains(got, "Quoted text") {
		t.Errorf("expected case-insensitive From: to strip; got:\n%q", got)
	}
}
