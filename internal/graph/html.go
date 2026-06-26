package graph

import (
	"regexp"
	"strings"
)

// Compiled at package init for performance.
var (
	reBr         = regexp.MustCompile(`(?i)<br\s*/?>`)
	reClosePDiv  = regexp.MustCompile(`(?i)</(p|div)>`)
	reAt         = regexp.MustCompile(`(?i)<at>(.*?)</at>`)
	reAttachment = regexp.MustCompile(`(?i)<attachment[^>]*>`)
	reTag        = regexp.MustCompile(`<[^>]+>`)
	reNewlines   = regexp.MustCompile(`\n([ \t]*\n){2,}`)

	// ANSI-aware patterns (non-greedy, single-line content only).
	reBold    = regexp.MustCompile(`(?i)<(b|strong)>(.*?)</(b|strong)>`)
	reItalic  = regexp.MustCompile(`(?i)<(em|i)>(.*?)</(em|i)>`)
	reAtANSI  = regexp.MustCompile(`(?i)<at>(.*?)</at>`)
)

// HTMLToText converts a Teams HTML snippet to plain text.
func HTMLToText(html string) string {
	s := html
	s = reBr.ReplaceAllString(s, "\n")
	s = reClosePDiv.ReplaceAllString(s, "\n")
	s = reAt.ReplaceAllString(s, "@$1")
	s = reAttachment.ReplaceAllString(s, "[attachment]")
	s = reTag.ReplaceAllString(s, "")
	s = decodeEntities(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = reNewlines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// HTMLToANSI converts a Teams HTML snippet to ANSI-escaped text for terminal display.
func HTMLToANSI(html string) string {
	s := html
	// Apply ANSI styling before stripping tags.
	s = reBold.ReplaceAllString(s, "\033[1m$2\033[0m")
	s = reItalic.ReplaceAllString(s, "\033[3m$2\033[0m")
	s = reAtANSI.ReplaceAllString(s, "\033[1;36m@$1\033[0m")
	// Now apply the same cleanup as HTMLToText (at-mentions already replaced above).
	s = reBr.ReplaceAllString(s, "\n")
	s = reClosePDiv.ReplaceAllString(s, "\n")
	s = reAttachment.ReplaceAllString(s, "[attachment]")
	s = reTag.ReplaceAllString(s, "")
	s = decodeEntities(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = reNewlines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// decodeEntities replaces the small set of HTML entities Teams uses.
func decodeEntities(s string) string {
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&quot;", "\"")
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	return s
}
