package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/spf13/cobra"
)

// NewHistoryCmd returns the "history" command.
func NewHistoryCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var pretty bool
	var limit int
	var sinceStr string
	var beforeStr string
	var cursor string
	var origID bool
	var typeFilter string

	cmd := &cobra.Command{
		Use:   "history <ref>",
		Short: "List messages in a chat or channel",
		Long: `List recent messages in a chat or channel, newest first.

Date filtering (--since / --before) uses server-side $filter where supported.
Meeting-type chats (IDs containing @thread.v2) do not support $filter on
createdDateTime; for those, the command fetches pages newest-first and stops
once all messages on a page predate --since. A narrow --since window is
recommended for high-volume meeting chats to avoid fetching many pages.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("usage: teamscli history <ref>")
			}

			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)

			r, err := graph.ParseRef(args[0], cache)
			if err != nil {
				return err
			}
			if r.Kind != graph.RefChat && r.Kind != graph.RefChannel {
				return fmt.Errorf("history requires a chat or channel ref (chat:<id> or team:<T>/channel:<C>)")
			}

			c, err := graph.NewClient(profile)
			if err != nil {
				return err
			}

			if limit <= 0 {
				limit = 20
			}

			var since, before time.Time
			if sinceStr != "" {
				since, err = graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("--since: %w", err)
				}
			}
			if beforeStr != "" {
				before, err = graph.ParseDateFlag(beforeStr)
				if err != nil {
					return fmt.Errorf("--before: %w", err)
				}
			}

			ctx := context.Background()
			w := cmd.OutOrStdout()

			// Determine containerRef for formatting hints (uses short IDs unless --orig-id).
			var containerRef string
			switch r.Kind {
			case graph.RefChat:
				containerRef = "chat:" + shortRef(r.ChatID, origID)
			case graph.RefChannel:
				containerRef = "channel:" + shortRef(r.ChannelID, origID)
			}

			// Build the short-ID version of the input ref for the pagination hint.
			shortInputRef := containerRef

			// Resolve cursor:XXXXXXXX → raw URL before passing to any backend.
			resolvedCursor := cursor
			if cache != nil && strings.HasPrefix(cursor, "cursor:") {
				short := strings.TrimPrefix(cursor, "cursor:")
				if raw, err := cache.ResolveCursor(short); err == nil {
					resolvedCursor = raw
				}
			}

			var msgs []graph.ChatMessage
			var nextLink string

			if r.Kind == graph.RefChannel {
				// Channel history uses the Plane A CSA backend (Graph's
				// ChannelMessage.Read.All is admin-gated in the SAP tenant).
				pc := planea.NewClient(profile)
				msgs, nextLink, err = planea.FetchChannelMessages(ctx, pc, profile, r.TeamID, r.ChannelID, limit, since, before, resolvedCursor)
				if err != nil {
					return err
				}
			} else if resolvedCursor != "" {
				// Cursor is the raw nextLink URL; fetch exactly that page.
				page, pageErr := c.GetPage(ctx, resolvedCursor)
				if pageErr != nil {
					return pageErr
				}
				if err := json.Unmarshal(page.Value, &msgs); err != nil {
					return fmt.Errorf("decoding messages: %w", err)
				}
				nextLink = page.NextLink
			} else {
				msgs, nextLink, err = graph.ListChatMessages(ctx, c, r.ChatID, limit, since, before)
				if err != nil {
					return err
				}
			}

			for _, m := range msgs {
				if typeFilter != "" {
					if graph.MessageType(m) != typeFilter {
						continue
					}
				}
				blobs, bodyOverride := identifyMessageBlobs(cache, m)
				if bodyOverride != "" {
					m.Body.Content = bodyOverride
				}
				if asJSON {
					obj := graph.FormatMessageJSON(m, blobs)
					if obj == nil {
						continue
					}
					if err := json.NewEncoder(w).Encode(obj); err != nil {
						return err
					}
				} else {
					out := formatMsgMaybePrettyWithBlobs(m, containerRef, pretty, buildAttBlobIDs(m, blobs), blobs)
					if out == "" {
						continue
					}
					fmt.Fprint(w, out)
				}
			}

			// Store nextLink as a short opaque cursor before emitting.
			emitCursor := nextLink
			if cache != nil && nextLink != "" {
				if short := cache.StoreCursor(nextLink); short != "" {
					emitCursor = "cursor:" + short
				}
			}

			if emitCursor != "" {
				if asJSON {
					if err := json.NewEncoder(w).Encode(map[string]any{
						"_pagination": map[string]any{
							"next_cursor": emitCursor,
						},
					}); err != nil {
						return err
					}
				} else {
					fmt.Fprintf(w, "\n→ teamscli history %s --cursor %s\n", shortInputRef, emitCursor)
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&pretty, "pretty", false, "use ANSI formatting for message bodies")
	cmd.Flags().IntVar(&limit, "limit", 20, "maximum number of messages to return")
	cmd.Flags().StringVar(&sinceStr, "since", "", "return messages on or after this date (YYYY-MM-DD, Nd, today, etc.)")
	cmd.Flags().StringVar(&beforeStr, "before", "", "return messages on or before this date")
	cmd.Flags().StringVar(&cursor, "cursor", "", "pagination cursor (nextLink URL from previous call)")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().StringVar(&typeFilter, "type", "", "filter by message type: message, recording, callStarted, callEnded, transcriptAvailable, membersAdded, membersRemoved, chatRenamed, appEvent")
	return cmd
}
