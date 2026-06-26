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

// NewCalendarCmd returns the calendar command with subcommands list/show/today/next.
func NewCalendarCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "calendar",
		Short: "Browse your Outlook calendar",
	}
	cmd.AddCommand(
		newCalendarListCmd(),
		newCalendarShowCmd(),
		newCalendarTodayCmd(),
		newCalendarNextCmd(),
	)
	return cmd
}

// ── list ────────────────────────────────────────────────────────────────────

func newCalendarListCmd() *cobra.Command {
	var (
		sinceStr  string
		beforeStr string
		limit     int
		profile   string
		asJSON    bool
		origID    bool
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List calendar events",
		RunE: func(c *cobra.Command, args []string) error {
			profile, _ = keychain.ResolveDefault()

			var since, before time.Time
			if sinceStr != "" {
				t, err := graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("--since: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
				since = t
			}
			if beforeStr != "" {
				t, err := graph.ParseDateFlag(beforeStr)
				if err != nil {
					return fmt.Errorf("--before: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
				before = t
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			events, err := graph.ListCalendarEvents(context.Background(), client, since, before, limit)
			if err != nil {
				return err
			}

			cache := cacheFor(profile)
			out := c.OutOrStdout()
			if asJSON {
				return calendarListJSON(out, events, cache)
			}
			calendarListPlain(out, events, cache, origID)
			return nil
		},
	}

	cmd.Flags().StringVar(&sinceStr, "since", "", "start date (default: today midnight)")
	cmd.Flags().StringVar(&beforeStr, "before", "", "end date (default: since+7d)")
	cmd.Flags().IntVar(&limit, "limit", 0, "max events (default 50)")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in output instead of short IDs")
	return cmd
}

func calendarListPlain(w io.Writer, events []graph.CalendarEvent, cache *idcache.Cache, origID bool) {
	now := time.Now().Local()
	today := now.Truncate(24 * time.Hour)
	currentYear := now.Year()
	for _, e := range events {
		if cache != nil {
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(e.ID),
				Kind:     idcache.KindMeeting,
				NativeID: e.ID,
				Display:  e.Subject,
				LastSeen: time.Now(),
			})
		}
		start := graph.EventStartTime(e)
		end := parseDateTimeTimeZoneLocal(e.End)
		var timeLabel string
		if e.IsAllDay {
			// Graph all-day end is exclusive (midnight of next day), so subtract one day.
			lastDay := end.Local().Add(-24 * time.Hour).Truncate(24 * time.Hour)
			if lastDay.After(today) {
				var dateFmt string
				if lastDay.Year() == currentYear {
					dateFmt = "2 January"
				} else {
					dateFmt = "2 January 2006"
				}
				timeLabel = fmt.Sprintf("[All day, until %s]", lastDay.Format(dateFmt))
			} else {
				timeLabel = "[All day]"
			}
		} else {
			timeLabel = fmt.Sprintf("%s - %s", start.Local().Format("15:04"), end.Local().Format("15:04"))
		}
		var flags []string
		if e.IsOnlineMeeting {
			flags = append(flags, "[Online]")
		}
		if e.IsCancelled {
			flags = append(flags, "[Cancelled]")
		}
		flags = append(flags, "["+graph.MyResponseLabel(e)+"]")
		suffix := "  " + strings.Join(flags, " ")
		fmt.Fprintf(w, "%s  %s%s\n",
			timeLabel, e.Subject, suffix)
		fmt.Fprintf(w, "    organizer: %s <%s>\n",
			e.Organizer.EmailAddress.Name, e.Organizer.EmailAddress.Address)
		fmt.Fprintf(w, "    → teamscli read event:%s\n\n", shortRef(e.ID, origID))
	}
}

func calendarListJSON(w io.Writer, events []graph.CalendarEvent, cache *idcache.Cache) error {
	enc := json.NewEncoder(w)
	for _, e := range events {
		if cache != nil {
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(e.ID),
				Kind:     idcache.KindMeeting,
				NativeID: e.ID,
				Display:  e.Subject,
				LastSeen: time.Now(),
			})
		}
		joinURL := ""
		if e.OnlineMeeting != nil {
			joinURL = e.OnlineMeeting.JoinURL
		}
		start := parseDateTimeTimeZoneLocal(e.Start).Local()
		end := parseDateTimeTimeZoneLocal(e.End).Local()
		obj := map[string]any{
			"id":              e.ID,
			"short_id":        idcache.KindedShortID(idcache.KindMeeting, e.ID),
			"subject":         e.Subject,
			"start":           start.Format("2006-01-02T15:04:05.0000000"),
			"end":             end.Format("2006-01-02T15:04:05.0000000"),
			"isAllDay":        e.IsAllDay,
			"isOnlineMeeting": e.IsOnlineMeeting,
			"isCancelled":     e.IsCancelled,
			"organizer":       e.Organizer.EmailAddress.Name,
			"joinUrl":         joinURL,
			"responseStatus":  graph.MyResponseLabel(e),
		}
		if err := enc.Encode(obj); err != nil {
			return err
		}
	}
	return nil
}

// parseDateTimeTimeZoneLocal parses the given DateTimeTimeZone into a time.Time
// using the named timezone. If TimeZone is empty or "UTC", UTC is used so that
// the caller can call .Local() to get the user's local time.
func parseDateTimeTimeZoneLocal(dt graph.DateTimeTimeZone) time.Time {
	loc := time.UTC
	if dt.TimeZone != "" && dt.TimeZone != "UTC" {
		if l, err := time.LoadLocation(dt.TimeZone); err == nil {
			loc = l
		}
	}
	const full = "2006-01-02T15:04:05.0000000"
	const short = "2006-01-02T15:04:05"
	if t, err := time.ParseInLocation(full, dt.DateTime, loc); err == nil {
		return t
	}
	if t, err := time.ParseInLocation(short, dt.DateTime, loc); err == nil {
		return t
	}
	return time.Time{}
}

// ── show ────────────────────────────────────────────────────────────────────

func newCalendarShowCmd() *cobra.Command {
	var profile string
	var showBody bool
	var origID bool

	cmd := &cobra.Command{
		Use:   "show <eventId>",
		Short: "Show a calendar event in full detail",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			cache := cacheFor(profile)
			r, err := graph.ParseRef(args[0], cache)
			if err != nil {
				return fmt.Errorf("invalid event ref %q: %w", args[0], err)
			}
			if r.Kind != graph.RefEvent && r.Kind != graph.RefMeeting {
				return fmt.Errorf("calendar show requires an event or meeting ref (e.g. event:<id>); got %q", args[0])
			}
			eventID := r.EventID
			if eventID == "" {
				eventID = r.MeetingID
			}
			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}
			event, err := graph.GetCalendarEvent(context.Background(), client, eventID)
			if err != nil {
				return err
			}
			printCalendarEventDetail(c.OutOrStdout(), event, showBody, cache, origID)
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&showBody, "show-body", false, "include the event body/description")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in output instead of short IDs")
	return cmd
}

func printCalendarEventDetail(w io.Writer, e graph.CalendarEvent, showBody bool, cache *idcache.Cache, origID bool) {
	if cache != nil {
		cache.UpsertSilent(idcache.Entry{
			ShortID:  idcache.ShortID(e.ID),
			Kind:     idcache.KindMeeting,
			NativeID: e.ID,
			Display:  e.Subject,
			LastSeen: time.Now(),
		})
	}

	start := graph.EventStartTime(e)
	end := parseDateTimeTimeZoneLocal(e.End)

	fmt.Fprintf(w, "subject:   %s\n", e.Subject)
	fmt.Fprintf(w, "time:      %s – %s\n",
		start.Local().Format("2006-01-02 15:04"), end.Local().Format("15:04 MST"))
	fmt.Fprintf(w, "organizer: %s <%s>\n",
		e.Organizer.EmailAddress.Name, e.Organizer.EmailAddress.Address)
	fmt.Fprintf(w, "response:  %s\n", graph.MyResponseLabel(e))

	if len(e.Attendees) > 0 {
		fmt.Fprintln(w, "attendees:")
		for _, a := range e.Attendees {
			fmt.Fprintf(w, "  %s <%s>  [%s]\n",
				a.EmailAddress.Name, a.EmailAddress.Address, a.Status.Response)
		}
	}
	if e.Location != nil && e.Location.DisplayName != "" {
		fmt.Fprintf(w, "location:  %s\n", e.Location.DisplayName)
	}

	if showBody && e.Body != nil && e.Body.Content != "" {
		body := e.Body.Content
		if e.Body.ContentType == "html" {
			body = graph.HTMLToText(body)
		}
		if body != "" {
			fmt.Fprintf(w, "body:\n%s\n", body)
		}
	}

	joinURL := ""
	if e.OnlineMeeting != nil && e.OnlineMeeting.JoinURL != "" {
		joinURL = e.OnlineMeeting.JoinURL
	} else if e.OnlineMeetingURL != "" {
		joinURL = e.OnlineMeetingURL
	}
	if joinURL != "" {
		fmt.Fprintf(w, "join:      %s\n", joinURL)
		if chatID := graph.MeetingChatID(joinURL); chatID != "" {
			var chatRef string
			if origID {
				chatRef = "chat:" + chatID
			} else {
				chatRef = idcache.KindedShortID(idcache.KindChat, chatID)
			}
			fmt.Fprintf(w, "    → teamscli meetings transcript %s\n", chatRef)
		}
	}
}

// ── today ───────────────────────────────────────────────────────────────────

func newCalendarTodayCmd() *cobra.Command {
	var profile string
	var origID bool
	var noCancelled bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "today",
		Short: "List today's calendar events",
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			now := time.Now()
			todayMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			tomorrowMidnight := todayMidnight.Add(24 * time.Hour)

			events, err := graph.ListCalendarEvents(context.Background(), client, todayMidnight, tomorrowMidnight, 0)
			if err != nil {
				return err
			}
			if noCancelled {
				filtered := events[:0]
				for _, e := range events {
					if !e.IsCancelled {
						filtered = append(filtered, e)
					}
				}
				events = filtered
			}
			cache := cacheFor(profile)
			if asJSON {
				return calendarListJSON(c.OutOrStdout(), events, cache)
			}
			calendarListPlain(c.OutOrStdout(), events, cache, origID)
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in output instead of short IDs")
	cmd.Flags().BoolVar(&noCancelled, "no-cancelled", false, "hide cancelled events")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	return cmd
}

// ── next ────────────────────────────────────────────────────────────────────

func newCalendarNextCmd() *cobra.Command {
	var profile string
	var showBody bool
	var origID bool
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "next",
		Short: "Show the next upcoming calendar event",
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			now := time.Now()
			end := now.Add(7 * 24 * time.Hour)
			events, err := graph.ListCalendarEvents(context.Background(), client, now, end, 0)
			if err != nil {
				return err
			}

			cache := cacheFor(profile)
			for _, e := range events {
				if graph.EventStartTime(e).After(now) {
					if asJSON {
						return calendarListJSON(c.OutOrStdout(), []graph.CalendarEvent{e}, cache)
					}
					printCalendarEventDetail(c.OutOrStdout(), e, showBody, cache, origID)
					return nil
				}
			}
			if asJSON {
				return nil
			}
			fmt.Fprintln(c.OutOrStdout(), "no upcoming events in the next 7 days")
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&showBody, "show-body", false, "include the event body/description")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in output instead of short IDs")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	return cmd
}
