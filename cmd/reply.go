package cmd

import (
	"context"
	"fmt"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// NewReplyCmd returns the reply command: teamscli reply [<text>] --to <ref> [--file <path>] [--profile]
func NewReplyCmd() *cobra.Command {
	var (
		to      string
		file    string
		profile string
		origID  bool
	)

	cmd := &cobra.Command{
		Use:   "reply [<text>]",
		Short: "Reply to a chat or channel message",
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			if to == "" {
				return fmt.Errorf("--to is required — specify a message ref, e.g. --to chat:<id>:<msgId>")
			}

			cache := cacheFor(profile)

			r, err := graph.ParseRef(to, cache)
			if err != nil {
				return fmt.Errorf("--to: %w", err)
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
			ctx := context.Background()

			switch r.Kind {
			case graph.RefChatMessage:
				if !graph.IsWriteAllowed(r.ChatID) {
					return fmt.Errorf("chat %q is not in the write-allow list; add it to graph.AllowedWriteChats", r.ChatID)
				}
				msg, err := graph.SendChatMessage(ctx, client, r.ChatID, body, ct)
				if err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "sent\n→ teamscli read chat:%s:%s\n",
					shortRef(r.ChatID, origID), msg.ID)

			case graph.RefChannelMessage:
				if !graph.IsWriteAllowed(r.ChannelID) {
					return fmt.Errorf("channel %q is not in the write-allow list; add it to graph.AllowedWriteChats", r.ChannelID)
				}
				reply, err := graph.ReplyToChannelMessage(ctx, client, r.TeamID, r.ChannelID, r.MessageID, body, ct)
				if err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "sent\n→ teamscli read channel:%s:%s:%s\n",
					shortRef(r.ChannelID, origID), r.MessageID, reply.ID)

			default:
				return fmt.Errorf("--to must be a chat message ref (chat:<id>:<msgId>) or channel message ref (team:<T>/channel:<C>:<msgId>)")
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "message ref to reply to")
	cmd.Flags().StringVar(&file, "file", "", "read reply body from file")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}
