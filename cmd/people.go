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
	if u.JobTitle != "" {
		fmt.Fprintf(w, "%s  %s  [%s]\n", u.DisplayName, u.UserPrincipalName, u.JobTitle)
	} else {
		fmt.Fprintf(w, "%s  %s\n", u.DisplayName, u.UserPrincipalName)
	}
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
	})
}

// NewPeopleCmd returns the "people" command.
func NewPeopleCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var origID bool

	cmd := &cobra.Command{
		Use:   "people <query>",
		Short: "Search for people by name or email (use \"Last, First\" for best results)",
		Long: `Search for people in the directory by email address, UPN, or display name.

The Graph /me/people and /users endpoints match against display-name tokens.
Most Exchange tenants store names as "Surname, Givenname", so queries in that form
reliably match. Queries in "First Last" order are automatically retried as
"Last, First" when the initial search returns no results.

Preferred query forms (fastest, most reliable):
  • Last name only:          teamscli people Smith
  • Last, First:             teamscli people "Smith, Jane"
  • Email / UPN:             teamscli people jane.smith@example.com

For broader search across all directory fields, use:
  teamscli search --users <query>`,
		Example: `  teamscli people smith
  teamscli people "Smith, Jane"        # Last, First → most reliable
  teamscli people jane.smith@example.com
  teamscli people "Jane Smith"         # auto-retried as "Smith, Jane"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("usage: teamscli people <query>")
			}
			query := args[0]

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

			users, err := graph.SearchPeople(context.Background(), c, query)
			if err != nil {
				return err
			}

			if len(users) == 0 {
				// "First Last" → retry as "Last, First" (SAP/Exchange display-name convention).
				if retried := commaRetry(query); retried != "" {
					users, err = graph.SearchPeople(context.Background(), c, retried)
					if err != nil {
						return err
					}
					if len(users) == 0 {
						fmt.Fprintf(cmd.OutOrStdout(), "no users found for %q\n", query)
						return nil
					}
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "no users found for %q\n", query)
					return nil
				}
			}

			w := cmd.OutOrStdout()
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
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}

// commaRetry converts "First Last" → "Last, First" for a retry when the
// initial query returns no results. Returns "" when the query already
// contains a comma or is not exactly two whitespace-separated words.
func commaRetry(query string) string {
	if strings.ContainsRune(query, ',') {
		return ""
	}
	parts := strings.Fields(query)
	if len(parts) != 2 {
		return ""
	}
	return parts[1] + ", " + parts[0]
}
