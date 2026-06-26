package cmd

import (
	"strings"

	"github.com/cgrossde/teamscli/internal/graph"
)

// PrettyThread formats a message and its replies with ANSI colors.
// Used by read --pretty and history --pretty.
//
// The root message is rendered with HTMLToANSI body. Each reply is
// indented with "  ↳ " and also rendered with HTMLToANSI body.
func PrettyThread(root graph.ChatMessage, replies []graph.ChatMessage) string {
	var b strings.Builder

	b.WriteString(formatPrettyMessage(root, ""))
	for _, r := range replies {
		b.WriteString(formatPrettyMessage(r, "  ↳ "))
	}
	return b.String()
}

// formatPrettyMessage renders a single ChatMessage for terminal display.
// prefix is prepended to every line (used for indenting replies).
func formatPrettyMessage(m graph.ChatMessage, prefix string) string {
	var b strings.Builder

	sender := graph.SenderName(m)
	body := graph.HTMLToANSI(m.Body.Content)

	b.WriteString(prefix)
	// bold sender name via ANSI
	b.WriteString("\033[1m")
	b.WriteString(sender)
	b.WriteString("\033[0m")
	b.WriteString("\n")

	// indent continuation lines of the body with the same prefix
	lines := strings.Split(body, "\n")
	for _, line := range lines {
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteString("\n")
	}

	return b.String()
}
