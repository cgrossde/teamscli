package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/cgrossde/teamscli/internal/planea/trouter"
	"github.com/spf13/cobra"
)

// validLiveTypes is the set of accepted --type values for `live`.
var validLiveTypes = map[string]bool{
	"message":  true,
	"mention":  true,
	"reply":    true,
	"reaction": true,
	"call":     true,
	"edit":     true,
	"delete":   true,
	"presence": true,
}

// NewLiveCmd returns the "live" streaming command.
func NewLiveCmd() *cobra.Command {
	var (
		profile    string
		asJSON     bool
		pretty     bool
		inRefs     []string
		typeFilter []string
	)

	c := &cobra.Command{
		Use:   "live",
		Short: "Stream real-time Teams events (messages, reactions, presence) via Trouter",
		Long: `Stream real-time Teams events pushed over the Trouter WebSocket.

Events are emitted as they happen — no polling. The stream is open-ended;
press Ctrl-C to stop.

Requires Plane A credentials (including Plane A token). Run:
  teamscli auth login --profile <profile>

Event types: message, mention, reply, reaction, call, edit, delete, presence.
Use --type to filter; --in to scope to specific chats or channels.

Presence events have no conversation context and are not filtered by --in.
Calendar events are not delivered by Trouter; use: teamscli activity --type calendar`,
		Example: `  teamscli live
  teamscli live --json
  teamscli live --in chat:8d4f2e1a --type message --type reaction
  teamscli live --type presence
  teamscli live --profile work`,
		RunE: func(c *cobra.Command, args []string) error {
			// Validate --type values.
			for _, t := range typeFilter {
				if !validLiveTypes[t] {
					if t == "calendar" {
						return fmt.Errorf("--type calendar is not supported by live (use: teamscli activity --type calendar)")
					}
					return fmt.Errorf("unknown --type %q; accepted: message, mention, reply, reaction, call, edit, delete, presence", t)
				}
			}

			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			// Build conversation filter set from --in refs.
			filterThreads := make(map[string]bool)
			for _, ref := range inRefs {
				threadID, err := resolveInRef(ref, profile)
				if err != nil {
					return fmt.Errorf("--in %q: %w", ref, err)
				}
				filterThreads[threadID] = true
			}

			// Build type filter set.
			filterTypes := make(map[string]bool, len(typeFilter))
			for _, t := range typeFilter {
				filterTypes[t] = true
			}

			// Set up Trouter client.
			tm := planea.NewTokenManager(profile)
			stm := planea.NewSkypeTokenManager(tm)
			tp := trouter.NewPlaneATokenProvider(tm, stm)
			tc := trouter.NewClient(profile, tp)

			// Optionally load selfMRI from planea snapshot for mention detection.
			// Uses Background context since this is a local cache read.
			snap := planea.NewSnapshotManager(profile, planea.NewClient(profile))
			if me, err := snap.Get(context.Background()); err == nil && me.MRI != "" {
				tc.SetSelfMRI(me.MRI)
			}

			ctx, cancel := liveSignalContext()
			defer cancel()

			events, err := tc.Connect(ctx)
			if err != nil {
				return fmt.Errorf("trouter connect: %w", err)
			}

			out := c.OutOrStdout()
			bw := bufio.NewWriter(out)

			for ev := range events {
				// Apply type filter (never filter _reconnect).
				if len(filterTypes) > 0 && ev.Type != trouter.TypeReconnect {
					if !filterTypes[ev.Type] {
						continue
					}
				}

				// Apply --in filter.
				if len(filterThreads) > 0 {
					if ev.Type == "presence" {
						// Presence has no thread — drop when --in is set.
						continue
					}
					if ev.Type != trouter.TypeReconnect {
						threadID := ev.ChatID
						if threadID == "" && ev.Channel != nil {
							threadID = ev.Channel.Ref
						}
						if !filterThreads[threadID] {
							continue
						}
					}
				}

				if asJSON {
					if err := json.NewEncoder(bw).Encode(ev); err != nil {
						return err
					}
				} else if pretty {
					writeLivePretty(bw, ev)
				} else {
					writeLivePlain(bw, ev)
				}
				bw.Flush()
			}

			return nil
		},
	}

	c.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	c.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON — one JSON object per event, no footer")
	c.Flags().BoolVar(&pretty, "pretty", false, "ANSI-coloured output")
	c.Flags().StringArrayVar(&inRefs, "in", nil, "scope to conversation ref(s): chat:<id>, team:<id>/channel:<id> (repeatable)")
	c.Flags().StringArrayVar(&typeFilter, "type", nil, "filter to event type(s) (repeatable): message, mention, reply, reaction, call, edit, delete, presence")

	return c
}

// resolveInRef resolves a --in ref to the native thread ID it represents.
// Accepted: chat:<short|native>, team:<id>/channel:<id>, channel:<id>.
func resolveInRef(ref, profile string) (string, error) {
	ref = strings.TrimSpace(ref)
	switch {
	case strings.HasPrefix(ref, "chat:"):
		id := strings.TrimPrefix(ref, "chat:")
		if id == "" {
			return "", fmt.Errorf("empty chat ID")
		}
		if idcache.IsShortID(id) {
			cache := cacheFor(profile)
			if cache != nil {
				entry, err := cache.Resolve(id, idcache.KindChat)
				if err == nil {
					return entry.NativeID, nil
				}
			}
		}
		return id, nil

	case strings.HasPrefix(ref, "team:") && strings.Contains(ref, "/channel:"):
		parts := strings.SplitN(ref, "/channel:", 2)
		if len(parts) != 2 || parts[1] == "" {
			return "", fmt.Errorf("invalid channel ref %q", ref)
		}
		chanID := parts[1]
		if idcache.IsShortID(chanID) {
			cache := cacheFor(profile)
			if cache != nil {
				entry, err := cache.Resolve(chanID, idcache.KindChannel)
				if err == nil {
					return entry.NativeID, nil
				}
			}
		}
		return chanID, nil

	case strings.HasPrefix(ref, "channel:"):
		id := strings.TrimPrefix(ref, "channel:")
		if idcache.IsShortID(id) {
			cache := cacheFor(profile)
			if cache != nil {
				entry, err := cache.Resolve(id, idcache.KindChannel)
				if err == nil {
					return entry.NativeID, nil
				}
			}
		}
		return id, nil

	default:
		return "", fmt.Errorf("unsupported ref format %q; use chat:<id> or team:<id>/channel:<id>", ref)
	}
}

// writeLivePlain writes one event in the plain-text streaming format.
func writeLivePlain(w io.Writer, ev trouter.Event) {
	if ev.Type == trouter.TypeReconnect {
		fmt.Fprintf(w, "[%s] reconnected\n\n", formatEventTime(ev.CreatedDateTime))
		return
	}

	ts := formatEventTime(ev.CreatedDateTime)
	actor := ev.From
	if actor == "" {
		actor = ev.MRI
	}
	loc := ev.Ref
	if ev.Surface == "channel" && ev.Channel != nil {
		loc = ev.Channel.Ref
	}
	if loc == "" {
		loc = ev.MRI // presence events
	}

	header := fmt.Sprintf("[%s] %s %s", ts, actor, ev.EventName)
	if loc != "" {
		header += " · " + loc
	}
	fmt.Fprintln(w, header)

	switch ev.Type {
	case "presence":
		fmt.Fprintf(w, "    %s / %s\n", ev.Availability, ev.Activity)
	default:
		if ev.SourceRef != "" {
			fmt.Fprintf(w, "    → teamscli read %s\n", ev.SourceRef)
		}
	}
	fmt.Fprintln(w)
}

// ANSI escape codes for --pretty output.
const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiCyan   = "\033[36m"
	ansiYellow = "\033[33m"
)

// writeLivePretty writes one event with ANSI colouring.
func writeLivePretty(w io.Writer, ev trouter.Event) {
	if ev.Type == trouter.TypeReconnect {
		fmt.Fprintf(w, "%s[%s] reconnected%s\n\n", ansiDim, formatEventTime(ev.CreatedDateTime), ansiReset)
		return
	}

	ts := formatEventTime(ev.CreatedDateTime)
	actor := ev.From
	if actor == "" {
		actor = ev.MRI
	}
	loc := ev.Ref
	if ev.Surface == "channel" && ev.Channel != nil {
		loc = ev.Channel.Ref
	}
	if loc == "" {
		loc = ev.MRI
	}

	locPart := ""
	if loc != "" {
		locPart = ansiDim + " · " + loc + ansiReset
	}

	fmt.Fprintf(w, "%s[%s]%s %s%s%s %s%s\n",
		ansiDim, ts, ansiReset,
		ansiBold, actor, ansiReset,
		ev.EventName,
		locPart,
	)

	switch ev.Type {
	case "presence":
		fmt.Fprintf(w, "    %s%s / %s%s\n", ansiYellow, ev.Availability, ev.Activity, ansiReset)
	default:
		if ev.SourceRef != "" {
			fmt.Fprintf(w, "    %s→ teamscli read %s%s\n", ansiCyan, ev.SourceRef, ansiReset)
		}
	}
	fmt.Fprintln(w)
}

// formatEventTime converts an RFC 3339 timestamp to a local HH:MM display string.
func formatEventTime(rfc3339 string) string {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return rfc3339
	}
	return t.Local().Format("15:04")
}

// liveSignalContext returns a context that is cancelled on SIGINT or SIGTERM.
// The cancel function should always be called to release resources.
func liveSignalContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case <-sigCh:
			cancel()
		case <-ctx.Done():
		}
		signal.Stop(sigCh)
	}()
	return ctx, cancel
}
