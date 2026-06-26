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


func meText(w io.Writer, u graph.User, origID bool) {
	if origID {
		fmt.Fprintf(w, "%s\t%s\tMRI: 8:orgid:%s\n", u.DisplayName, u.UserPrincipalName, u.ID)
	} else {
		fmt.Fprintf(w, "%s\t%s\tMRI: 8:orgid:%s\tshort_id: %s\n", u.DisplayName, u.UserPrincipalName, u.ID, idcache.KindedShortID(idcache.KindUser, u.ID))
	}
	if u.JobTitle != "" {
		fmt.Fprintf(w, "%s\n", u.JobTitle)
	}
}

func meJSON(w io.Writer, u graph.User) error {
	return json.NewEncoder(w).Encode(map[string]any{
		"id":                u.ID,
		"short_id":          idcache.KindedShortID(idcache.KindUser, u.ID),
		"displayName":       u.DisplayName,
		"userPrincipalName": u.UserPrincipalName,
		"mail":              u.Mail,
		"jobTitle":          u.JobTitle,
	})
}

// NewMeCmd returns the "me" command.
func NewMeCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var origID bool

	cmd := &cobra.Command{
		Use:   "me",
		Short: "Show your Microsoft Teams identity",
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

			u, err := graph.GetMe(context.Background(), c)
			if err != nil {
				return err
			}

			if cache := cacheFor(profile); cache != nil {
				cache.UpsertSilent(idcache.Entry{
					ShortID:  idcache.ShortID(u.ID),
					Kind:     idcache.KindUser,
					NativeID: u.ID,
					Display:  u.DisplayName,
					UPN:      u.UserPrincipalName,
					LastSeen: time.Now(),
				})
			}

			if asJSON {
				return meJSON(cmd.OutOrStdout(), u)
			}
			meText(cmd.OutOrStdout(), u, origID)
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "show native IDs instead of short IDs in plain-text output")
	return cmd
}
