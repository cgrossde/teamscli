package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// NewMeetingsCmd returns the meetings command with subcommands.
// meetings list is backed by the calendar API (isOnlineMeeting=true filter) because
// OnlineMeetings.Read requires admin consent in the Microsoft 365 tenant.
// meetings show is an alias for calendar show.
// meetings transcript uses browser automation against the SharePoint recording page.
func NewMeetingsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "meetings",
		Short: "Browse Teams meetings (via calendar)",
	}
	cmd.AddCommand(
		newMeetingsListCmd(),
		newMeetingsShowCmd(),
		newMeetingsTranscriptCmd(),
		newMeetingsTranscriptsCmd(),
		newMeetingAcquireTranscriptsCmd(),
		newMeetingsRecordingsCmd(),
	)
	return cmd
}

// ── list ────────────────────────────────────────────────────────────────────

func newMeetingsListCmd() *cobra.Command {
	var (
		sinceStr  string
		beforeStr string
		profile   string
		asJSON    bool
		limit     int
		origID    bool
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Teams meetings from your calendar",
		Long: `List Teams meetings from your Outlook calendar (isOnlineMeeting=true).

Backed by /me/calendarView with Calendars.Read — no OnlineMeetings.Read required.`,
		Example: `  teamscli meetings list
  teamscli meetings list --since 7d
  teamscli meetings list --since today --before tomorrow
  teamscli meetings list --json`,
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}

			var since, before time.Time
			var err error
			if sinceStr != "" {
				since, err = graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("--since: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
			}
			if beforeStr != "" {
				before, err = graph.ParseDateFlag(beforeStr)
				if err != nil {
					return fmt.Errorf("--before: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			events, err := graph.ListCalendarEvents(context.Background(), client, since, before, limit)
			if err != nil {
				return err
			}

			// Filter to online meetings only.
			meetings := make([]graph.CalendarEvent, 0, len(events))
			for _, e := range events {
				if e.IsOnlineMeeting {
					meetings = append(meetings, e)
				}
			}

			cache := cacheFor(profile)
			out := c.OutOrStdout()
			if asJSON {
				return meetingsListJSON(out, meetings, cache)
			}
			meetingsListPlain(out, meetings, cache, origID)
			return nil
		},
	}

	cmd.Flags().StringVar(&sinceStr, "since", "", "start date (default: today)")
	cmd.Flags().StringVar(&beforeStr, "before", "", "end date (default: +7 days)")
	cmd.Flags().IntVar(&limit, "limit", 0, "max results (default 50)")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in output instead of short IDs")
	return cmd
}

func meetingsListPlain(w io.Writer, meetings []graph.CalendarEvent, cache *idcache.Cache, origID bool) {
	if len(meetings) == 0 {
		fmt.Fprintln(w, "(no meetings)")
		return
	}
	for _, e := range meetings {
		if cache != nil {
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(e.ID),
				Kind:     idcache.KindMeeting,
				NativeID: e.ID,
				Display:  e.Subject,
				LastSeen: time.Now(),
			})
		}
		t := graph.EventStartTime(e)
		joinURL := ""
		if e.OnlineMeeting != nil {
			joinURL = e.OnlineMeeting.JoinURL
		}
		fmt.Fprintf(w, "%s  %s\n", t.Local().Format("2006-01-02 15:04"), e.Subject)
		if joinURL != "" {
			fmt.Fprintf(w, "    join: %s\n", joinURL)
		}
		eRef := e.ID
		if !origID {
			eRef = idcache.KindedShortID(idcache.KindMeeting, e.ID)
		}
		fmt.Fprintf(w, "    → teamscli calendar show %s\n\n", eRef)
	}
}

func meetingsListJSON(w io.Writer, meetings []graph.CalendarEvent, cache *idcache.Cache) error {
	enc := json.NewEncoder(w)
	for _, e := range meetings {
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
		obj := map[string]any{
			"id":        e.ID,
			"short_id":  idcache.KindedShortID(idcache.KindMeeting, e.ID),
			"subject":   e.Subject,
			"start":     e.Start,
			"end":       e.End,
			"organizer": e.Organizer.EmailAddress.Address,
			"joinUrl":   joinURL,
		}
		if err := enc.Encode(obj); err != nil {
			return err
		}
	}
	return nil
}

// ── show ────────────────────────────────────────────────────────────────────

func newMeetingsShowCmd() *cobra.Command {
	var (
		profile  string
		asJSON   bool
		showBody bool
		origID   bool
	)

	cmd := &cobra.Command{
		Use:   "show <eventId>",
		Short: "Show Teams meeting details (alias for calendar show)",
		Long: `Show full details for a Teams meeting by its calendar event ID.

This is an alias for 'teamscli calendar show <eventId>'.
The event ID comes from 'teamscli meetings list --json' (id field).`,
		Args: cobra.ExactArgs(1),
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
				return fmt.Errorf("meetings show requires an event or meeting ref (e.g. meeting:<id>); got %q", args[0])
			}
			eventID := r.EventID
			if eventID == "" {
				eventID = r.MeetingID
			}
			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			e, err := graph.GetCalendarEvent(context.Background(), client, eventID)
			if err != nil {
				return err
			}

			if cache != nil {
				cache.UpsertSilent(idcache.Entry{
					ShortID:  idcache.ShortID(e.ID),
					Kind:     idcache.KindMeeting,
					NativeID: e.ID,
					Display:  e.Subject,
					LastSeen: time.Now(),
				})
			}

			out := c.OutOrStdout()
			if asJSON {
				joinURL := ""
				if e.OnlineMeeting != nil {
					joinURL = e.OnlineMeeting.JoinURL
				}
				return json.NewEncoder(out).Encode(map[string]any{
					"id":        e.ID,
					"short_id":  idcache.KindedShortID(idcache.KindMeeting, e.ID),
					"subject":   e.Subject,
					"start":     e.Start,
					"end":       e.End,
					"organizer": e.Organizer.EmailAddress.Address,
					"joinUrl":   joinURL,
					"attendees": e.Attendees,
				})
			}

			printCalendarEventDetail(out, e, showBody, cache, origID)
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&showBody, "show-body", false, "include the event body/description")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in output instead of short IDs")
	return cmd
}

// ── transcript ──────────────────────────────────────────────────────────────

func newMeetingsTranscriptCmd() *cobra.Command {
	var (
		flags        transcriptFetchFlags
		recordingURL string
	)

	cmd := &cobra.Command{
		Use:   "transcript [ref]",
		Short: "Fetch a Teams meeting transcript",
		Long: `Fetch a Teams meeting transcript.

Provide a ref — transcript:<meetingId>:<transcriptId>, event:<eventId>,
meeting:<join-url>, meeting:<onlineMeetingId>, or chat:<chatId> — or pass
--recording-url with a specific SharePoint recording URL from
'teamscli meetings recordings --json'.

Supported refs:
  transcript:<meetingId>:<transcriptId>   direct Graph download
  event:<eventId>                         calendar event; resolves the join URL
  meeting:<join-url>                      Teams meetup-join URL
  meeting:<onlineMeetingId>               opaque Graph online meeting ID
  chat:<chatId>                           meeting chat (browser path)

The default --source auto uses the Graph transcript API when the access token
has the required scopes (OnlineMeetings.Read, OnlineMeetingTranscript.Read.All)
and automatically falls back to the headless-Chrome/SharePoint path when those
scopes are absent. The fallback adds a "note:" line after the transcript (a
"note" field with --json). Use --source graph to force Graph (and get a
corrective error instead of a fallback), or --source browser to force Chrome.

The browser path scans the meeting chat for a completed recording, then
downloads the full speaker-attributed transcript via the SharePoint session in
the teamscli Chrome profile. For event: refs and with --date it only accepts a
recording of that occurrence and fails otherwise; chat: refs without --date
use the newest recording. --id is Graph-only. With --recording-url it uses
that exact recording and skips chat discovery. It requires 'teamscli auth login' to have run at
least once, a completed recording, and Google Chrome or Chromium.`,
		Example: `  teamscli meetings transcript transcript:<meeting-id>:<transcript-id>
  teamscli meetings transcript event:AAMkADI2YWY...
  teamscli meetings transcript meeting:https://teams.microsoft.com/l/meetup-join/...
  teamscli meetings transcript chat:19:abc123@unq.gbl.spaces --source browser
  teamscli meetings transcript --recording-url 'https://contoso-my.sharepoint.com/:v:/p/alice_smith/example'
  teamscli meetings transcript event:AAMkADI2YWY... --vtt
  teamscli meetings transcript transcript:<meeting-id>:<transcript-id> --json`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return cobra.MaximumNArgs(1)(cmd, args)
			}
			if recordingURL != "" && len(args) != 0 {
				return fmt.Errorf("ref and --recording-url are mutually exclusive")
			}
			if recordingURL == "" && len(args) == 0 {
				return fmt.Errorf("provide a chat ref or --recording-url")
			}
			if recordingURL != "" {
				return validateSharePointRecordingURL(recordingURL)
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			if recordingURL != "" {
				return runTranscriptRecordingURL(c, recordingURL, flags)
			}
			return runTranscriptFetch(c, args, flags)
		},
	}

	cmd.Flags().StringVar(&flags.Profile, "profile", "", "credential profile")
	cmd.Flags().StringVar(&flags.Source, "source", "auto", "transcript source: auto, graph, or browser")
	cmd.Flags().StringVar(&flags.ID, "id", "", "transcript ID to select when a meeting has several transcripts")
	cmd.Flags().StringVar(&flags.Date, "date", "", "select the transcript created on this UTC date (YYYY-MM-DD)")
	cmd.Flags().BoolVar(&flags.VTT, "vtt", false, "output raw VTT (Graph source only)")
	cmd.Flags().BoolVar(&flags.JSON, "json", false, "emit one JSON object: topic, source, meetingId, transcriptId, createdDateTime, transcript or vtt")
	cmd.Flags().StringVar(&flags.Out, "out", "", "write the transcript to a file (0600, no overwrite) instead of stdout")
	cmd.Flags().StringVar(&recordingURL, "recording-url", "", "exact SharePoint recording URL to transcribe (browser source)")
	cmd.Flags().StringVar(&flags.ChromeProfile, "chrome-profile", "", "Chrome user-data-dir override (browser source; default: ~/.config/teamscli/chrome-profile)")
	cmd.Flags().IntVar(&flags.Timeout, "timeout", 90, "browser timeout in seconds")
	cmd.Flags().BoolVar(&flags.NoHeadless, "no-headless", false, "open a visible Chrome window (browser source; for debugging SSO issues)")
	return cmd
}

func validateSharePointRecordingURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return fmt.Errorf("--recording-url must be an HTTPS SharePoint URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "sharepoint.com" && !strings.HasSuffix(host, ".sharepoint.com") {
		return fmt.Errorf("--recording-url must use a sharepoint.com host")
	}
	return nil
}

// ── recordings ──────────────────────────────────────────────────────────────

func newMeetingsRecordingsCmd() *cobra.Command {
	var (
		profile string
		asJSON  bool
	)

	cmd := &cobra.Command{
		Use:   "recordings <chat:chatId>",
		Short: "List recording URLs from a meeting chat",
		Long: `List all recording URLs found in a meeting chat.

Scans the meeting chat history for callRecordingEventMessageDetail system
messages and returns each recording URL (SharePoint stream.aspx). No
OnlineMeetings.Read admin consent is required — only Chat.ReadWrite.

The chat ref comes from 'teamscli chats list --type meeting' or from the
drill-down hint on 'teamscli meetings list'.`,
		Example: `  teamscli meetings recordings chat:19:abc123@thread.v2
  teamscli meetings recordings chat:46fe4bf4
  teamscli meetings recordings chat:46fe4bf4 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				var err error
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
			if r.Kind != graph.RefChat {
				return fmt.Errorf("recordings requires a chat ref (chat:<chatId>); got %q", args[0])
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			recs, err := graph.FindAllMeetingRecordings(context.Background(), client, r.ChatID)
			if err != nil {
				if errors.Is(err, graph.ErrNoRecording) {
					return fmt.Errorf("no recordings found in chat %s\n"+
						"The meeting must have been recorded and the recording marked 'success'.\n"+
						"System messages (callRecordingEventMessageDetail) are only visible in meeting-type chats.", r.ChatID)
				}
				return fmt.Errorf("scanning meeting chat for recordings: %w", err)
			}

			w := c.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(w)
				for _, rec := range recs {
					obj := map[string]any{
						"url":         rec.URL,
						"displayName": rec.DisplayName,
						"duration":    rec.Duration,
						"createdAt":   rec.CreatedAt.Format(time.RFC3339),
					}
					if err := enc.Encode(obj); err != nil {
						return err
					}
				}
				return nil
			}

			for i, rec := range recs {
				if len(recs) > 1 {
					fmt.Fprintf(w, "[%d] ", i+1)
				}
				if rec.DisplayName != "" {
					fmt.Fprintf(w, "%s\n", rec.DisplayName)
				}
				if !rec.CreatedAt.IsZero() {
					fmt.Fprintf(w, "recorded: %s\n", rec.CreatedAt.Local().Format("2006-01-02 15:04"))
				}
				if rec.Duration != "" {
					fmt.Fprintf(w, "duration: %s\n", rec.Duration)
				}
				fmt.Fprintf(w, "url:      %s\n", rec.URL)
				if i < len(recs)-1 {
					fmt.Fprintln(w)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON (one object per recording)")
	return cmd
}
