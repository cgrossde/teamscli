package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// NewIDCmd returns the "id" command for bidirectional ID lookups.
func NewIDCmd() *cobra.Command {
	var profile string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "id <id>",
		Short: "Look up a short ID or native ID in the ID cache",
		Long: `Translate between short IDs and native Microsoft Graph IDs.

Accepts either a short ID (8 hex chars, optionally prefixed with kind) or a
native Graph ID and prints the other form along with display name and kind.

Examples:
  teamscli id a1b2c3d4            # look up any short ID
  teamscli id chat:a1b2c3d4       # look up with kind hint
  teamscli id 19:abc123@unq.gbl.spaces  # reverse lookup: native → short
  teamscli id AAMkAGM2Y2M...      # calendar event native → short`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache, err := idcache.Open(profile)
			if err != nil {
				return fmt.Errorf("cannot open ID cache: %w\nRun a list command first (e.g. teamscli chats list) to populate the cache.", err)
			}

			input := args[0]
			w := c.OutOrStdout()

			// Detect kind prefix.
			kind, bare := splitKindPrefix(input)

			var entry idcache.Entry

			if kind != "" && idcache.IsShortID(bare) {
				// Kind-prefixed short ID: chat:a1b2c3d4
				entry, err = cache.Resolve(bare, kind)
			} else if idcache.IsShortID(bare) && kind == "" {
				// Bare short ID: a1b2c3d4 — search across all kinds.
				entry, err = cache.ResolveAny(bare)
			} else {
				// Native ID (with or without kind prefix): reverse lookup.
				if kind != "" {
					entry, err = cache.ResolveNative(bare, kind)
				} else {
					entry, err = cache.ResolveNativeAny(input)
				}
			}

			if err != nil {
				if errors.Is(err, idcache.ErrNotFound) {
					return fmt.Errorf("ID %q not found in cache — run a list command to populate it (e.g. teamscli chats list, teamscli teams list)", input)
				}
				return fmt.Errorf("id lookup: %w", err)
			}

			if asJSON {
				return json.NewEncoder(w).Encode(map[string]any{
					"short_id":  idcache.KindedShortID(entry.Kind, entry.NativeID),
					"kind":      string(entry.Kind),
					"native_id": entry.NativeID,
					"display":   entry.Display,
					"upn":       entry.UPN,
					"last_seen": entry.LastSeen.UTC().Format(time.RFC3339),
				})
			}

			fmt.Fprintf(w, "kind:      %s\n", entry.Kind)
			fmt.Fprintf(w, "short_id:  %s\n", idcache.KindedShortID(entry.Kind, entry.NativeID))
			fmt.Fprintf(w, "native_id: %s\n", entry.NativeID)
			fmt.Fprintf(w, "display:   %s\n", entry.Display)
			if entry.UPN != "" {
				label := "upn"
				if entry.Kind == idcache.KindChannel {
					label = "team_id"
				}
				fmt.Fprintf(w, "%s: %s\n", label, entry.UPN)
			}
			fmt.Fprintf(w, "last_seen: %s\n", entry.LastSeen.Format("2006-01-02 15:04"))
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON output")
	return cmd
}

// splitKindPrefix splits a string like "chat:a1b2c3d4" into (KindChat, "a1b2c3d4").
// Returns ("", s) if there is no recognised kind prefix.
func splitKindPrefix(s string) (idcache.Kind, string) {
	for _, k := range []idcache.Kind{idcache.KindChat, idcache.KindTeam, idcache.KindChannel, idcache.KindUser, idcache.KindMeeting, idcache.KindBlob} {
		prefix := string(k) + ":"
		if len(s) > len(prefix) && s[:len(prefix)] == prefix {
			return k, s[len(prefix):]
		}
	}
	// Also handle "event:" as an alias for KindMeeting
	if len(s) > len("event:") && s[:len("event:")] == "event:" {
		return idcache.KindMeeting, s[len("event:"):]
	}
	return "", s
}
