package graph

import (
	"regexp"
	"strings"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
)

// mdConverter is built once at package init and reused for all conversions.
// converter.Converter is safe for concurrent use.
var mdConverter *converter.Converter

func init() {
	mdConverter = converter.NewConverter(
		converter.WithPlugins(
			base.NewBasePlugin(),
			commonmark.NewCommonmarkPlugin(),
			table.NewTablePlugin(),
		),
	)
}

// HTMLToMarkdown converts an HTML email body to Markdown suitable for LLM
// consumption.
//
// Pre-processing strips <style>, <script>, <head>, and <o:p> tags before
// parsing. The result is post-processed by cleanMarkdown.
func HTMLToMarkdown(html string) string {
	// Pre-clean: remove tags whose entire subtree should be dropped.
	html = reStyleTag.ReplaceAllString(html, "")
	html = reScriptTag.ReplaceAllString(html, "")
	html = reHeadTag.ReplaceAllString(html, "")
	html = reOPTag.ReplaceAllString(html, "")

	md, err := mdConverter.ConvertString(html)
	if err != nil {
		// Fallback: strip all tags manually.
		md = HTMLToText(html)
	}
	return cleanMarkdown(md)
}

// cleanMarkdown post-processes Markdown output:
//   - decodes residual HTML entities (&lt; &gt; &amp; &quot; &#39;) that survive
//     the converter when they appear inside attribute-like text rather than tags
//   - trims trailing whitespace on each line
//   - collapses runs of > 2 consecutive blank lines to exactly 2
//   - removes standalone CID image references (![alt](cid:...)) that are
//     orphan inline-image placeholders — they resolve to nothing without
//     an attachment fetch
func cleanMarkdown(md string) string {
	// Decode HTML entities that the converter leaves as literal text.
	// This happens when Outlook encodes its reply-header block as plain
	// HTML text (e.g. "Tran, Nguyen &lt;email&gt;") rather than as tags.
	md = strings.ReplaceAll(md, "&lt;", "<")
	md = strings.ReplaceAll(md, "&gt;", ">")
	md = strings.ReplaceAll(md, "&amp;", "&")
	md = strings.ReplaceAll(md, "&quot;", "\"")
	md = strings.ReplaceAll(md, "&#39;", "'")
	md = strings.ReplaceAll(md, "&nbsp;", " ")

	lines := strings.Split(md, "\n")
	out := make([]string, 0, len(lines))
	blanks := 0
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			blanks++
			if blanks <= 2 {
				out = append(out, "")
			}
			continue
		}
		// Drop standalone CID image lines.
		if reCIDImage.MatchString(line) {
			continue
		}
		blanks = 0
		out = append(out, line)
	}
	result := strings.Join(out, "\n")
	return strings.TrimSpace(result)
}

// stripQuotedReplies cuts an email body at the first line that looks like the
// beginning of a quoted reply chain. Used only in threaded mode.
//
// Recognised markers (case-insensitive, line-anchored):
//
//	^From:\s                  — plain text From: header
//	^\*\*From:\*\*            — Outlook bold-markdown From: header (after HTML→MD)
//	^On .* wrote:             — "On <date>, <name> wrote:" various forms
//	^----- Original Message --
//	^____…                    — Outlook horizontal rule (32+ underscores)
//
// Everything from the first matching line to end-of-body is dropped. If no
// marker is found, the body is returned unchanged.
func stripQuotedReplies(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if reQuoteFrom.MatchString(line) ||
			reQuoteFromBold.MatchString(line) ||
			reQuoteOn.MatchString(line) ||
			reQuoteOrigMsg.MatchString(line) ||
			reQuoteHRule.MatchString(line) {
			trimmed := strings.Join(lines[:i], "\n")
			return strings.TrimRight(trimmed, " \t\n")
		}
	}
	return body
}

// ---------------------------------------------------------------------------
// compiled regexes
// ---------------------------------------------------------------------------

var (
	// Tag-removal patterns applied before HTML→Markdown conversion.
	reStyleTag  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reScriptTag = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	reHeadTag   = regexp.MustCompile(`(?is)<head[^>]*>.*?</head>`)
	reOPTag     = regexp.MustCompile(`(?i)</?o:p[^>]*>`)

	// Orphan CID image line: ![alt](cid:...) — alt is optional.
	reCIDImage = regexp.MustCompile(`^!\[[^\]]*\]\(cid:[^)]+\)\s*$`)

	// Quote markers — tested against individual lines.
	reQuoteFrom     = regexp.MustCompile(`(?i)^From:\s`)
	reQuoteFromBold = regexp.MustCompile(`(?i)^\*\*From:\*\*`) // Outlook bold reply header post-MD conversion
	reQuoteOn       = regexp.MustCompile(`(?i)^On\s.+wrote:\s*$`)
	reQuoteOrigMsg  = regexp.MustCompile(`(?i)^-----\s*Original Message\s*-----\s*$`)
	reQuoteHRule    = regexp.MustCompile(`^_{32,}\s*$`)
)
