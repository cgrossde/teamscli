package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

func teamText(w io.Writer, t graph.Team, origID bool) {
	id := t.ID
	if !origID {
		id = idcache.KindedShortID(idcache.KindTeam, t.ID)
	}
	fmt.Fprintf(w, "%s  (%s)\n", t.DisplayName, id)
	if t.Description != "" {
		desc := t.Description
		if len([]rune(desc)) > 60 {
			desc = string([]rune(desc)[:60])
		}
		fmt.Fprintf(w, "    %s\n", desc)
	}
	fmt.Fprintf(w, "    → teamscli channels list --team %s\n\n", id)
}

func teamJSON(w io.Writer, t graph.Team) error {
	return json.NewEncoder(w).Encode(map[string]any{
		"id":          t.ID,
		"short_id":    idcache.KindedShortID(idcache.KindTeam, t.ID),
		"displayName": t.DisplayName,
		"description": t.Description,
	})
}

func newTeamsListCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var origID bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List teams you belong to",
		RunE: func(cmd *cobra.Command, args []string) error {
			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			c, err := graph.NewClient(profile)
			if err != nil {
				return err
			}

			teams, err := graph.ListTeams(context.Background(), c)
			if err != nil {
				return err
			}

			cache := cacheFor(profile)
			w := cmd.OutOrStdout()
			for _, t := range teams {
				if cache != nil {
					cache.UpsertSilent(idcache.Entry{
						ShortID:  idcache.ShortID(t.ID),
						Kind:     idcache.KindTeam,
						NativeID: t.ID,
						Display:  t.DisplayName,
						LastSeen: time.Now(),
					})
				}
				if asJSON {
					if err := teamJSON(w, t); err != nil {
						return err
					}
				} else {
					teamText(w, t, origID)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs in drill-down hints instead of short IDs")
	return cmd
}

// NewTeamsCmd returns the "teams" parent command.
func NewTeamsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "teams",
		Short: "Manage Microsoft Teams teams",
	}
	cmd.AddCommand(newTeamsListCmd())
	return cmd
}
