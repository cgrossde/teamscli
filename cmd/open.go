package cmd

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"runtime"
	"strings"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/spf13/cobra"
)

const (
	teamsBundle   = "com.microsoft.teams2"
	outlookBundle = "com.microsoft.Outlook"

	teamsBase = "https://teams.microsoft.com"
)

// NewOpenCmd returns the "open" command.
func NewOpenCmd() *cobra.Command {
	var profile string
	var printOnly bool

	cmd := &cobra.Command{
		Use:   "open <ref>",
		Short: "Open a Teams or Outlook resource in the native app",
		Long: `Open a Teams or Outlook resource directly in the native desktop app.

Teams resources (chat, channel, message, meeting, user) are opened in the
Microsoft Teams desktop app via open -b com.microsoft.teams2.

Outlook resources (mail, thread, event) are not supported for direct
navigation on macOS — no URL scheme exists that opens a specific item in the
native Outlook desktop app. The command opens Outlook and prints the OWA
web link you can use in a browser.

Supported refs:
  chat:<id>                     open chat conversation
  chat:<id>:<msgId>             open chat and scroll to message
  channel:<id>                  open channel
  channel:<id>:<msgId>          open channel and scroll to message
  team:<id>                     open team (general channel)
  user:<upn>                    open 1:1 chat with person (or start new)
  event:<id>                    open meeting join URL in Teams (online meetings only);
                                  opens Outlook calendar for non-meeting events
  meeting:<id>                  alias for event:<id>
  mail:<id>                     opens Outlook; navigation to specific message not
                                  supported on macOS — prints OWA link
  thread:<id>                   same as mail:<id>`,
		Example: `  teamscli open chat:ec6c3175
  teamscli open channel:5517cd71
  teamscli open event:3e34840a
  teamscli open user:alice.smith@contoso.com
  teamscli open mail:a1b2c3d4 --url`,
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

			return openRef(context.Background(), c.OutOrStdout(), r, profile, cache, printOnly)
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&printOnly, "url", false, "print the URL without opening the app")
	return cmd
}

// openRef resolves the ref to a URL, then either opens it in the native app
// or prints it (when printOnly is true).
func openRef(ctx context.Context, w io.Writer, r graph.Ref, profile string, cache *idcache.Cache, printOnly bool) error {
	switch r.Kind {

	// -----------------------------------------------------------------------
	// Teams — chat
	// -----------------------------------------------------------------------

	case graph.RefChat:
		u := teamsBase + "/l/chat/" + url.PathEscape(r.ChatID) + "/conversations"
		return openTeams(ctx, w, u, printOnly)

	case graph.RefChatMessage:
		// context param must be URL-encoded JSON
		ctx_ := url.QueryEscape(`{"contextType":"chat"}`)
		u := fmt.Sprintf("%s/l/message/%s/%s?context=%s",
			teamsBase,
			url.PathEscape(r.ChatID),
			url.PathEscape(r.MessageID),
			ctx_,
		)
		return openTeams(ctx, w, u, printOnly)

	// -----------------------------------------------------------------------
	// Teams — channel
	// -----------------------------------------------------------------------

	case graph.RefChannel:
		u, err := channelURL(r.TeamID, r.ChannelID, "", profile, cache)
		if err != nil {
			return err
		}
		return openTeams(ctx, w, u, printOnly)

	case graph.RefChannelMessage:
		// For a channel message we use the /l/message/ form which requires
		// tenantId + groupId. Channel name is decorative but must be present.
		u, err := channelMessageURL(r.TeamID, r.ChannelID, r.MessageID, profile, cache)
		if err != nil {
			return err
		}
		return openTeams(ctx, w, u, printOnly)

	case graph.RefChannelReply:
		// Replies don't have a dedicated deep link — navigate to the parent post.
		u, err := channelMessageURL(r.TeamID, r.ChannelID, r.MessageID, profile, cache)
		if err != nil {
			return err
		}
		return openTeams(ctx, w, u, printOnly)

	// -----------------------------------------------------------------------
	// Teams — team
	// -----------------------------------------------------------------------

	case graph.RefTeam:
		// A team link requires the general channel ID and tenantId. We don't
		// have the general channel ID in a standalone team ref — use the
		// simpler /l/chat-style URL that opens the team's activity feed instead,
		// which works without a channel ID.
		tid, err := tenantID(ctx, profile)
		if err != nil {
			return err
		}
		u := fmt.Sprintf("%s/l/team/%s/conversations?groupId=%s&tenantId=%s",
			teamsBase,
			url.PathEscape(r.TeamID),
			url.QueryEscape(r.TeamID),
			url.QueryEscape(tid),
		)
		return openTeams(ctx, w, u, printOnly)

	// -----------------------------------------------------------------------
	// Teams — user (open or start 1:1 chat)
	// -----------------------------------------------------------------------

	case graph.RefUser:
		u := fmt.Sprintf("%s/l/chat/0/0?users=%s", teamsBase, url.QueryEscape(r.UserID))
		return openTeams(ctx, w, u, printOnly)

	// -----------------------------------------------------------------------
	// Teams — event / meeting
	// RefEvent and RefMeeting both carry an Outlook calendar event ID.
	// For online meetings, use the joinWebUrl from the calendar event.
	// For non-meeting events, open Outlook calendar.
	// -----------------------------------------------------------------------

	case graph.RefEvent, graph.RefMeeting:
		eventID := r.EventID
		if eventID == "" {
			eventID = r.MeetingID
		}
		client, err := graph.NewClient(profile)
		if err != nil {
			return fmt.Errorf("auth: %w — run: teamscli auth login", err)
		}
		event, err := graph.GetCalendarEvent(ctx, client, eventID)
		if err != nil {
			return fmt.Errorf("fetch event: %w", err)
		}
		if event.IsOnlineMeeting {
			joinURL := ""
			if event.OnlineMeeting != nil {
				joinURL = event.OnlineMeeting.JoinURL
			}
			if joinURL == "" {
				joinURL = event.OnlineMeetingURL
			}
			if joinURL != "" {
				return openTeams(ctx, w, joinURL, printOnly)
			}
		}
		// Non-meeting event or join URL missing — fall through to Outlook.
		return openOutlookCalendar(ctx, w, event.WebLink, printOnly)

	// -----------------------------------------------------------------------
	// Outlook — mail / thread
	// No URL scheme on macOS can navigate to a specific message in native
	// Outlook. Open the app and print the OWA link.
	// -----------------------------------------------------------------------

	case graph.RefMail:
		owaURL := buildOWAMessageURL(r.MailID)
		return openOutlookMail(ctx, w, owaURL, printOnly)

	case graph.RefMailThread:
		// No thread-level OWA deep link exists; construct a message-level URL
		// using the thread ID as a best-effort hint (OWA will resolve it).
		owaURL := buildOWAMessageURL(r.ThreadID)
		return openOutlookMail(ctx, w, owaURL, printOnly)

	default:
		return fmt.Errorf("unsupported ref kind for open")
	}
}

// -----------------------------------------------------------------------
// Teams helpers
// -----------------------------------------------------------------------

// openTeams opens url in the Teams desktop app via open -b, or prints it.
func openTeams(ctx context.Context, w io.Writer, u string, printOnly bool) error {
	fmt.Fprintf(w, "%s\n", u)
	if printOnly {
		return nil
	}
	return launch(ctx, teamsBundle, u)
}

// channelURL builds an /l/channel/ deep link. Channel display name comes from
// the ID cache (decorative — Teams ignores it for routing); falls back to
// "channel" if not cached.
func channelURL(teamID, channelID, channelName string, profile string, cache *idcache.Cache) (string, error) {
	if channelName == "" && cache != nil {
		if e, err := cache.ResolveNative(channelID, idcache.KindChannel); err == nil && e.Display != "" {
			channelName = e.Display
		}
	}
	if channelName == "" {
		channelName = "channel"
	}
	ctx := context.Background()
	tid, err := tenantID(ctx, profile)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/l/channel/%s/%s?groupId=%s&tenantId=%s",
		teamsBase,
		url.PathEscape(channelID),
		url.PathEscape(channelName),
		url.QueryEscape(teamID),
		url.QueryEscape(tid),
	), nil
}

// channelMessageURL builds an /l/message/ deep link for a channel post.
func channelMessageURL(teamID, channelID, messageID string, profile string, cache *idcache.Cache) (string, error) {
	channelName := ""
	teamName := ""
	if cache != nil {
		if e, err := cache.ResolveNative(channelID, idcache.KindChannel); err == nil {
			channelName = e.Display
		}
		if e, err := cache.ResolveNative(teamID, idcache.KindTeam); err == nil {
			teamName = e.Display
		}
	}
	if channelName == "" {
		channelName = "channel"
	}
	if teamName == "" {
		teamName = "team"
	}
	ctx := context.Background()
	tid, err := tenantID(ctx, profile)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"%s/l/message/%s/%s?tenantId=%s&groupId=%s&parentMessageId=%s&teamName=%s&channelName=%s&createdTime=%s",
		teamsBase,
		url.PathEscape(channelID),
		url.PathEscape(messageID),
		url.QueryEscape(tid),
		url.QueryEscape(teamID),
		url.QueryEscape(messageID),
		url.QueryEscape(teamName),
		url.QueryEscape(channelName),
		url.QueryEscape(messageID),
	), nil
}

// tenantID returns the AAD tenant ID from the Plane A snapshot (disk-cached).
func tenantID(ctx context.Context, profile string) (string, error) {
	pc := planea.NewClient(profile)
	sm := planea.NewSnapshotManager(profile, pc)
	snap, err := sm.Get(ctx)
	if err != nil {
		return "", fmt.Errorf("could not resolve tenant ID: %w — run: teamscli auth login", err)
	}
	if snap.TenantID == "" {
		return "", fmt.Errorf("tenant ID not in cache — run: teamscli auth reauth")
	}
	return snap.TenantID, nil
}

// -----------------------------------------------------------------------
// Outlook helpers
// -----------------------------------------------------------------------

// openOutlookMail opens Outlook (to wherever it last was) and prints the OWA
// link since macOS has no URL scheme to navigate to a specific message.
func openOutlookMail(ctx context.Context, w io.Writer, owaURL string, printOnly bool) error {
	fmt.Fprintf(w, "%s\n", owaURL)
	fmt.Fprintf(w, "note: macOS Outlook does not support navigating to a specific message via URL — open the link above in a browser, or find the message manually in Outlook\n")
	if printOnly {
		return nil
	}
	return launch(ctx, outlookBundle, "")
}

// openOutlookCalendar opens Outlook (to wherever it last was) and prints the
// OWA calendar event link.
func openOutlookCalendar(ctx context.Context, w io.Writer, webLink string, printOnly bool) error {
	if webLink != "" {
		fmt.Fprintf(w, "%s\n", webLink)
	}
	fmt.Fprintf(w, "note: macOS Outlook does not support navigating to a specific calendar event via URL — open the link above in a browser, or find the event manually in Outlook\n")
	if printOnly {
		if webLink == "" {
			fmt.Fprintf(w, "no web link available for this event\n")
		}
		return nil
	}
	return launch(ctx, outlookBundle, "")
}

// buildOWAMessageURL constructs the OWA permalink for a message by its native
// Exchange item ID. The ID must be URL-encoded because it is base64 and
// contains characters that are significant in URLs (+, /, =).
func buildOWAMessageURL(nativeID string) string {
	// Graph returns the EWS-format ID with URL-safe base64 (_/-) but OWA
	// expects standard base64 (+/=) in the ItemID parameter. Convert back.
	standard := strings.NewReplacer("_", "/", "-", "+").Replace(nativeID)
	encoded := url.QueryEscape(standard)
	return "https://outlook.office365.com/owa/?ItemID=" + encoded + "&exvsurl=1&viewmodel=ReadMessageItem"
}

// -----------------------------------------------------------------------
// Launch
// -----------------------------------------------------------------------

// launch opens url in the app identified by bundleID using macOS open -b.
// When url is empty, the app is simply brought to the foreground.
// On non-macOS systems it returns an informative error.
func launch(ctx context.Context, bundleID, u string) error {
	if runtime.GOOS != "darwin" {
		if u != "" {
			return fmt.Errorf("open is only supported on macOS — copy the URL above and open it manually")
		}
		return fmt.Errorf("open is only supported on macOS")
	}
	args := []string{"-b", bundleID}
	if u != "" {
		args = append(args, u)
	}
	cmd := exec.CommandContext(ctx, "open", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("open -b %s: %s", bundleID, msg)
		}
		return fmt.Errorf("open -b %s: %w", bundleID, err)
	}
	return nil
}

// isDarwin reports whether the current OS is macOS. Exposed as a function
// so tests can call it without importing runtime directly.
func isDarwin() bool { return runtime.GOOS == "darwin" }
