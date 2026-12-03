package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/spf13/cobra"
)

const activityPreviewMax = 120

// truncateRunes truncates s to at most n runes, appending "…" if truncated.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "…"
}

// shortActionURL returns a display-safe version of a teams.microsoft.com deeplink
// for plain-text output. The eventId query param is opaque and very long; we show
// just the path so the line stays scannable. The full URL is in --json actionUrl.
func shortActionURL(u string) string {
	if u == "" {
		return ""
	}
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i]
	}
	return u
}

// NewActivityCmd returns the "activity" command.
func NewActivityCmd() *cobra.Command {
	var (
		profile    string
		asJSON     bool
		unread     bool
		sinceStr   string
		origID     bool
		full       bool
		typeFilter []string
		cursor     string
	)

	cmd := &cobra.Command{
		Use:   "activity",
		Short: "Show your recent Microsoft Teams activity (mentions, reactions, calls, and calendar notifications)",
		Long: `Show activity from the Teams 48:notifications feed via Plane A.

Activity types: mention, reply, reaction, call, appCard (calendar/app), message.
By default all types are returned. Use --type to narrow.

Cursor-based incremental fetch: each run advances a persisted cursor so the
next run returns only new notifications. --since (or --full) rescans the
window instead and resets the cursor to the current position. Newest first.

Requires Plane A credentials. Run: teamscli auth reauth`,
		Example: `  teamscli activity
  teamscli activity --since 7d
  teamscli activity --type reaction --type call
  teamscli activity --full --since 14d
  teamscli activity --json`,
		RunE: func(c *cobra.Command, args []string) error {
			var since time.Time
			if sinceStr != "" {
				var err error
				since, err = graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("invalid --since value %q: %w\nAccepted: today, yesterday, YYYY-MM-DD, Nd/Nw/Nm", sinceStr, err)
				}
			}

			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			// --since asks for a time window, which only a full scan honours;
			// the persisted cursor would return just what arrived since the last run.
			if sinceStr != "" && cursor == "" {
				full = true
			}
			resolvedCursor := cursor
			if resolvedCursor == "" && !full {
				var err error
				resolvedCursor, err = planea.LoadCursor(profile)
				if err != nil {
					resolvedCursor = ""
				}
			}

			pc := planea.NewClient(profile)
			opts := planea.NotificationsOpts{
				Since:    since,
				Cursor:   resolvedCursor,
				Full:     full,
				Types:    typeFilter,
				PageSize: 50,
			}

			result, err := planea.GetNotifications(context.Background(), pc, profile, opts)
			if err != nil {
				if errors.Is(err, planea.ErrCursorInvalid) {
					return err
				}
				return err
			}

			// Always save the cursor the server returns — this resets to head after --full
			// so the next plain `teamscli activity` picks up from current position.
			if result.NextCursor != "" {
				_ = planea.SaveCursor(profile, result.NextCursor)
			}

			cache := cacheFor(profile)
			w := c.OutOrStdout()

			n := 0
			for _, item := range result.Items {
				if unread && item.IsRead {
					continue
				}
				n++

				if cache != nil && item.SourceThreadID != "" {
					kind := idcache.KindChat
					if item.Surface == "channel" {
						kind = idcache.KindChannel
					}
					cache.UpsertSilent(idcache.Entry{
						ShortID:  idcache.ShortID(item.SourceThreadID),
						Kind:     kind,
						NativeID: item.SourceThreadID,
						LastSeen: time.Now(),
					})
				}

				timeStr := item.Timestamp.Local().Format("2006-01-02 15:04")
				if item.Timestamp.IsZero() {
					timeStr = ""
				}

				threadRef, threadLabel := buildThreadRef(item, origID)
				sourceRef := buildSourceRef(item, origID)
				preview := truncateRunes(strings.TrimSpace(item.Preview), activityPreviewMax)

				if asJSON {
					if err := json.NewEncoder(w).Encode(buildJSONItem(item, threadRef, threadLabel, sourceRef)); err != nil {
						return err
					}
				} else {
					printPlainItem(w, n, item, timeStr, preview, threadRef, threadLabel, sourceRef, origID)
				}
			}

			if n == 0 && !asJSON {
				if full {
					fmt.Fprintln(w, "no activity in the requested window")
				} else {
					fmt.Fprintln(w, "no new activity since the last run")
					fmt.Fprintln(w, "→ teamscli activity --since 7d")
				}
			}

			if asJSON {
				pag := map[string]any{"has_more": false}
				if result.NextCursor != "" {
					pag["has_more"] = true
					pag["cursor"] = result.NextCursor
				}
				if err := json.NewEncoder(w).Encode(map[string]any{"_pagination": pag}); err != nil {
					return err
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&unread, "unread", false, "show only unread items")
	cmd.Flags().StringVar(&sinceStr, "since", "", "rescan activity after this date, ignoring the persisted cursor (today, yesterday, YYYY-MM-DD, Nd/Nw/Nm)")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().BoolVar(&full, "full", false, "ignore persisted cursor; re-scan from --since")
	cmd.Flags().StringArrayVar(&typeFilter, "type", nil, "filter to activity type(s): mention, reply, reaction, call, calendar, message (repeatable)")
	cmd.Flags().StringVar(&cursor, "cursor", "", "override cursor explicitly")

	return cmd
}

// printPlainItem writes one activity item in the numbered, verb-phrased plain-text format.
func printPlainItem(w interface{ Write([]byte) (int, error) }, n int, item planea.NotificationItem, timeStr, preview, threadRef, threadLabel, sourceRef string, origID bool) {
	verb := item.EventName()

	// Context prefix: channel name for channel items, nothing for DMs/appCards.
	var header string
	if item.Surface == "channel" && threadLabel != "" {
		header = fmt.Sprintf("[%d] #%s · %s %s · %s", n, threadLabel, item.FromDisplay, verb, timeStr)
	} else {
		header = fmt.Sprintf("[%d] %s %s · %s", n, item.FromDisplay, verb, timeStr)
	}
	fmt.Fprintln(w, header)

	if preview != "" {
		prefix := ""
		if item.Type == "reaction" {
			prefix = "on: "
		}
		fmt.Fprintln(w, "    "+prefix+preview)
	}

	// Drill-down.
	switch {
	case sourceRef != "":
		// Reaction, mention, reply: link directly to the source message.
		fmt.Fprintf(w, "    → teamscli read %s\n", sourceRef)
	case item.CalendarEventID != "":
		// Calendar item with a Graph-compatible AAMk event ID.
		fmt.Fprintf(w, "    → teamscli calendar show event:%s\n", shortRef(item.CalendarEventID, origID))
	case item.MeetingChatID != "":
		// Calendar item without a parseable AAMk event ID but with a meeting chat.
		// Note: this links to the meeting chat (in-meeting messages, recordings),
		// not the calendar entry — AQMk event IDs are not compatible with Graph
		// /me/events/{id} in this tenant.
		chatID := item.MeetingChatID
		if !origID {
			chatID = idcache.ShortID(item.MeetingChatID)
		}
		fmt.Fprintf(w, "    → teamscli history chat:%s  (meeting chat)\n", chatID)
	case threadRef != "":
		fmt.Fprintf(w, "    → teamscli history %s\n", threadRef)
	}
	fmt.Fprintln(w)
}

// buildJSONItem constructs the NDJSON object for one activity item.
func buildJSONItem(item planea.NotificationItem, threadRef, threadLabel, sourceRef string) map[string]any {
	obj := map[string]any{
		"event":           item.EventName(),
		"type":            item.Type,
		"subtype":         item.Subtype,
		"from":            item.FromDisplay,
		"createdDateTime": item.Timestamp.UTC().Format(time.RFC3339),
		"isRead":          item.IsRead,
	}

	// from_mri only for human actors; calendar/call actors are self-references.
	if item.FromMRI != "" && item.Type != "calendar" && item.Type != "call" {
		obj["from_mri"] = item.FromMRI
	}

	if item.SourceThreadID != "" {
		if item.Surface == "channel" {
			obj["surface"] = "channel"
			obj["ref"] = threadRef
			obj["channel"] = map[string]any{"ref": threadRef, "name": threadLabel}
		} else {
			obj["surface"] = "chat"
			obj["chatId"] = item.SourceThreadID
			obj["ref"] = threadRef
		}
	}

	if sourceRef != "" {
		obj["sourceRef"] = sourceRef
	}

	// calendarRef: present when a Graph-compatible AAMk event ID could be extracted.
	if item.CalendarEventID != "" {
		obj["calendarRef"] = "event:" + idcache.ShortID(item.CalendarEventID)
	}

	if item.ActionURL != "" {
		obj["actionUrl"] = item.ActionURL
	}

	return obj
}

// buildThreadRef returns (ref string, display label) for the source thread of an item.
func buildThreadRef(item planea.NotificationItem, origID bool) (ref, label string) {
	if item.SourceThreadID == "" {
		return "", ""
	}
	threadID := item.SourceThreadID
	if !origID {
		threadID = idcache.ShortID(item.SourceThreadID)
	}
	if item.Surface == "channel" {
		return "channel:" + threadID, threadID
	}
	return "chat:" + threadID, threadID
}

// buildSourceRef returns a read ref pointing directly at the source message.
func buildSourceRef(item planea.NotificationItem, origID bool) string {
	if item.SourceThreadID == "" || item.SourceMessageID <= 0 {
		return ""
	}
	threadID := item.SourceThreadID
	if !origID {
		threadID = idcache.ShortID(item.SourceThreadID)
	}
	msgID := fmt.Sprintf("%d", item.SourceMessageID)
	if item.Surface == "channel" {
		return fmt.Sprintf("channel:%s:%s", threadID, msgID)
	}
	return fmt.Sprintf("chat:%s:%s", threadID, msgID)
}
