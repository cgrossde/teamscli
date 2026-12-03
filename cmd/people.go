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

func personText(w io.Writer, u graph.User, origID bool) {
	fmt.Fprintf(w, "%s  %s", u.DisplayName, u.UserPrincipalName)
	if u.Mail != "" && u.Mail != u.UserPrincipalName {
		fmt.Fprintf(w, "  %s", u.Mail)
	}
	var tags []string
	for _, v := range []string{u.JobTitle, u.Department} {
		if v != "" {
			tags = append(tags, v)
		}
	}
	if len(tags) > 0 {
		fmt.Fprintf(w, "  [%s]", strings.Join(tags, " · "))
	}
	fmt.Fprintln(w)
	if origID {
		fmt.Fprintf(w, "    → teamscli read user:%s\n\n", u.UserPrincipalName)
	} else {
		fmt.Fprintf(w, "    → teamscli read user:%s\n\n", shortRef(u.ID, origID))
	}
}

func personJSON(w io.Writer, u graph.User) error {
	return json.NewEncoder(w).Encode(map[string]any{
		"id":                u.ID,
		"short_id":          idcache.KindedShortID(idcache.KindUser, u.ID),
		"displayName":       u.DisplayName,
		"userPrincipalName": u.UserPrincipalName,
		"mail":              u.Mail,
		"jobTitle":          u.JobTitle,
		"department":        u.Department,
	})
}

func renderUsers(w io.Writer, users []graph.User, asJSON, origID bool, cache *idcache.Cache) error {
	for _, u := range users {
		if cache != nil {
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
			if err := personJSON(w, u); err != nil {
				return err
			}
		} else {
			personText(w, u, origID)
		}
	}
	return nil
}

// NewPeopleCmd returns the "people" command.
func NewPeopleCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var origID bool
	var limit int

	cmd := &cobra.Command{
		Use:   "people <query>",
		Short: "Search for people by name, email, alias, or identifier",
		Long: `Search for people in the directory by email address, UPN, or display name.

Graph directory search and Teams searchV2 run concurrently and are merged.
This handles both "First Last" and "Last, First", email/UPN, partial names,
aliases, and organization-specific identifiers. search --users uses the same lookup.`,
		Example: `  teamscli people smith
  teamscli people "Smith, Alice"
  teamscli people alice.smith@contoso.com
  teamscli people "Alice Smith" --limit 5`,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(strings.Join(args, " "))
			if query == "" {
				return fmt.Errorf("missing query — usage: teamscli people <name|email|alias>")
			}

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

			cache := cacheFor(profile)

			users, err := lookupUsers(context.Background(), c, profile, query, limit)
			if err != nil {
				return err
			}

			if len(users) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "no users found for %q\n", query)
				return nil
			}

			return renderUsers(cmd.OutOrStdout(), users, asJSON, origID, cache)
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().IntVar(&limit, "limit", 10, "maximum number of users to return")
	return cmd
}
