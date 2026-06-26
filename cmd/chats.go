package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)


func chatText(w io.Writer, ch graph.Chat, origID bool) {
	lastDate := ""
	if ch.LastUpdatedDateTime != "" {
		if t, err := time.Parse(time.RFC3339, ch.LastUpdatedDateTime); err == nil {
			lastDate = "  updated: " + t.Local().Format("2006-01-02")
		}
	}
	chatRef := "chat:" + ch.ID
	if !origID {
		chatRef = idcache.KindedShortID(idcache.KindChat, ch.ID)
	}
	fmt.Fprintf(w, "%s  [%s]%s\n    → teamscli history %s\n",
		graph.ChatDisplayName(ch), ch.ChatType, lastDate, chatRef)
}

func chatJSON(w io.Writer, ch graph.Chat) error {
	participants := make([]string, 0, len(ch.Members))
	for _, m := range ch.Members {
		if m.DisplayName != "" {
			participants = append(participants, m.DisplayName)
		}
	}
	return json.NewEncoder(w).Encode(map[string]any{
		"id":                  ch.ID,
		"short_id":            idcache.KindedShortID(idcache.KindChat, ch.ID),
		"chatType":            ch.ChatType,
		"topic":               ch.Topic,
		"displayName":         graph.ChatDisplayName(ch),
		"lastUpdatedDateTime": ch.LastUpdatedDateTime,
		"participants":        participants,
	})
}

func newChatsListCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var origID bool
	var chatType string
	var since string
	var cursor string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your chats",
		RunE: func(cmd *cobra.Command, args []string) error {
			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			var sinceTime time.Time
			if since != "" {
				var err error
				sinceTime, err = graph.ParseDateFlag(since)
				if err != nil {
					return fmt.Errorf("invalid --since value %q: %w", since, err)
				}
			}

			c, err := graph.NewClient(profile)
			if err != nil {
				return err
			}

			cache := cacheFor(profile)

			// Resolve cursor:XXXXXXXX → raw URL before passing to graph layer.
			resolvedCursor := cursor
			if cache != nil && strings.HasPrefix(cursor, "cursor:") {
				short := strings.TrimPrefix(cursor, "cursor:")
				if raw, err := cache.ResolveCursor(short); err == nil {
					resolvedCursor = raw
				}
			}

			chats, nextLink, err := graph.ListChats(context.Background(), c, chatType, sinceTime, resolvedCursor)
			if err != nil {
				return err
			}

			if cache != nil {
				for _, ch := range chats {
					cache.UpsertSilent(idcache.Entry{
						ShortID:  idcache.ShortID(ch.ID),
						Kind:     idcache.KindChat,
						NativeID: ch.ID,
						Display:  graph.ChatDisplayName(ch),
						LastSeen: time.Now(),
					})
				}
			}

			w := cmd.OutOrStdout()
			for _, ch := range chats {
				if asJSON {
					if err := chatJSON(w, ch); err != nil {
						return err
					}
				} else {
					chatText(w, ch, origID)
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
					return json.NewEncoder(w).Encode(map[string]any{
						"_pagination": map[string]any{"next_cursor": emitCursor},
					})
				}
				// Plain-text: reconstruct the next-page command with active flags.
				next := fmt.Sprintf("teamscli chats list --cursor %s", emitCursor)
				if chatType != "" {
					next += fmt.Sprintf(" --type %s", chatType)
				}
				if since != "" {
					next += fmt.Sprintf(" --since %s", since)
				}
				fmt.Fprintf(w, "\n→ %s\n", next)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().StringVar(&chatType, "type", "", "filter by chat type (oneOnOne, group, meeting)")
	cmd.Flags().StringVar(&since, "since", "", "only show chats updated on or after this date (today, yesterday, YYYY-MM-DD, Nd/Nw/Nm)")
	cmd.Flags().StringVar(&cursor, "cursor", "", "pagination cursor (nextLink from previous call)")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "show native IDs instead of short IDs in plain-text output")
	return cmd
}

// NewChatsCmd returns the "chats" parent command.
func NewChatsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chats",
		Short: "Manage Microsoft Teams chats",
	}
	cmd.AddCommand(newChatsListCmd())
	return cmd
}
