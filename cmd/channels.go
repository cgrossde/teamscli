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

func channelText(w io.Writer, ch graph.Channel, origID bool) {
	// For display and standalone refs, use kinded short IDs: channel:5517cd71
	// For compound refs embedded in team:.../channel:..., use bare short IDs (shortRef).
	var chDisplay string
	if origID {
		chDisplay = ch.ID
	} else {
		chDisplay = idcache.KindedShortID(idcache.KindChannel, ch.ID)
	}
	if ch.MembershipType != "" && ch.MembershipType != "standard" {
		fmt.Fprintf(w, "%s  (%s)  [%s]\n", ch.DisplayName, chDisplay, ch.MembershipType)
	} else {
		fmt.Fprintf(w, "%s  (%s)\n", ch.DisplayName, chDisplay)
	}
	fmt.Fprintf(w, "    → teamscli history channel:%s\n\n", shortRef(ch.ID, origID))
}

func channelJSON(w io.Writer, ch graph.Channel, teamID string) error {
	return json.NewEncoder(w).Encode(map[string]any{
		"id":             ch.ID,
		"short_id":       idcache.KindedShortID(idcache.KindChannel, ch.ID),
		"displayName":    ch.DisplayName,
		"membershipType": ch.MembershipType,
		"teamId":         teamID,
	})
}

func newChannelsListCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var teamID string
	var origID bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List channels in a team",
		RunE: func(cmd *cobra.Command, args []string) error {
			if teamID == "" {
				return fmt.Errorf("--team is required — run: teamscli teams list to find team IDs")
			}

			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			rawTeam := strings.TrimPrefix(teamID, "team:")
			if idcache.IsShortID(rawTeam) {
				if e, err := idcache.Open(profile); err == nil {
					if entry, err2 := e.Resolve(rawTeam, idcache.KindTeam); err2 == nil {
						teamID = entry.NativeID
					}
				}
			}

			c, err := graph.NewClient(profile)
			if err != nil {
				return err
			}

			channels, err := graph.ListChannels(context.Background(), c, teamID)
			if err != nil {
				return err
			}

			cache := cacheFor(profile)
			w := cmd.OutOrStdout()
			for _, ch := range channels {
				ch.TeamID = teamID
				if cache != nil {
					cache.UpsertSilent(idcache.Entry{
						ShortID:  idcache.ShortID(ch.ID),
						Kind:     idcache.KindChannel,
						NativeID: ch.ID,
						Display:  ch.DisplayName,
						UPN:      teamID,
						LastSeen: time.Now(),
					})
				}
				if asJSON {
					if err := channelJSON(w, ch, teamID); err != nil {
						return err
					}
				} else {
					channelText(w, ch, origID)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&teamID, "team", "", "team ID (required)")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in drill-down hints instead of short IDs")
	return cmd
}


// NewChannelsCmd returns the "channels" parent command.
func NewChannelsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "channels",
		Short: "Manage channels within a team",
	}
	cmd.AddCommand(newChannelsListCmd())
	return cmd
}
