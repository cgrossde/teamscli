package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// NewSendCmd returns the send command: teamscli send [<text>] --to <ref> [--file <path>] [--profile]
func NewSendCmd() *cobra.Command {
	var (
		to      string
		file    string
		profile string
		origID  bool
	)

	cmd := &cobra.Command{
		Use:   "send [<text>]",
		Short: "Send a message to a chat",
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			if to == "" {
				return fmt.Errorf("--to is required — specify a chat ref, e.g. --to chat:<id>")
			}

			cache := cacheFor(profile)

			r, err := graph.ParseRef(to, cache)
			if err != nil {
				return fmt.Errorf("--to: %w", err)
			}
			if r.Kind != graph.RefChat {
				return fmt.Errorf("--to must be a chat ref (e.g. chat:<id>); got kind %v", r.Kind)
			}
			chatID := r.ChatID

			if !graph.IsWriteAllowed(chatID) {
				return fmt.Errorf("chat %q is not in the write-allow list; add it to graph.AllowedWriteChats", chatID)
			}

			body, err := resolveBody(args, file, c.InOrStdin())
			if err != nil {
				return err
			}

			ct := contentType(body)

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			msg, err := graph.SendChatMessage(context.Background(), client, chatID, body, ct)
			if err != nil {
				return err
			}

			out := c.OutOrStdout()
			fmt.Fprintf(out, "sent\n→ teamscli read chat:%s:%s\n", shortRef(chatID, origID), msg.ID)
			return nil
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "destination chat ref, e.g. chat:<id>")
	cmd.Flags().StringVar(&file, "file", "", "read message body from file")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}

// extractChatID parses a --to value of the form "chat:<id>" and returns the chatID.
// Retained for backward compatibility; send now uses graph.ParseRef instead.
func extractChatID(to string) (string, error) {
	if !strings.HasPrefix(to, "chat:") {
		return "", fmt.Errorf("--to must be a chat ref (e.g. chat:<id>); got %q", to)
	}
	id := strings.TrimPrefix(to, "chat:")
	if id == "" {
		return "", fmt.Errorf("--to chat ref is missing the chat ID after 'chat:'")
	}
	return id, nil
}

// resolveBody returns the message body from: positional arg > --file > stdin.
func resolveBody(args []string, file string, stdin io.Reader) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("--file %q: %w", file, err)
		}
		return string(data), nil
	}
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", fmt.Errorf("reading stdin: %w", err)
	}
	return string(data), nil
}

// contentType infers "html" or "text" from the body content.
func contentType(body string) string {
	if strings.HasPrefix(strings.TrimSpace(body), "<") {
		return "html"
	}
	return "text"
}
