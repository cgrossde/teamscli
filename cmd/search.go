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
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/spf13/cobra"
)

// searchUsers prints people matching q.
func searchUsers(ctx context.Context, w io.Writer, c *graph.Client, q string, asJSON bool, cache *idcache.Cache, origID bool) error {
	users, err := graph.SearchPeople(ctx, c, q)
	if err != nil {
		return fmt.Errorf("search people: %w", err)
	}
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
			if err := json.NewEncoder(w).Encode(map[string]any{
				"id":                u.ID,
				"short_id":          idcache.KindedShortID(idcache.KindUser, u.ID),
				"displayName":       u.DisplayName,
				"userPrincipalName": u.UserPrincipalName,
				"mail":              u.Mail,
			}); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(w, "%s  %s  %s\n", u.DisplayName, u.UserPrincipalName, u.Mail)
			if origID {
				fmt.Fprintf(w, "  → teamscli read user:%s\n", u.UserPrincipalName)
			} else {
				fmt.Fprintf(w, "  → teamscli read user:%s\n", idcache.ShortID(u.ID))
			}
		}
	}
	return nil
}

// searchTeams prints teams whose name contains q (case-insensitive).
func searchTeams(ctx context.Context, w io.Writer, c *graph.Client, q string, asJSON bool, cache *idcache.Cache, origID bool) error {
	teams, err := graph.ListTeams(ctx, c)
	if err != nil {
		return fmt.Errorf("list teams: %w", err)
	}
	ql := strings.ToLower(q)
	for _, t := range teams {
		if !strings.Contains(strings.ToLower(t.DisplayName), ql) {
			continue
		}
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
			if err := json.NewEncoder(w).Encode(map[string]any{
				"id":          t.ID,
				"short_id":    idcache.KindedShortID(idcache.KindTeam, t.ID),
				"displayName": t.DisplayName,
			}); err != nil {
				return err
			}
		} else {
			teamRef := idcache.KindedShortID(idcache.KindTeam, t.ID)
			if origID {
				teamRef = t.ID
			}
			fmt.Fprintf(w, "%s  (%s)\n", t.DisplayName, teamRef)
			fmt.Fprintf(w, "    → teamscli channels list --team %s\n", teamRef)
		}
	}
	return nil
}

// searchChannels finds channels matching q, scoped to teamID when non-empty.
func searchChannels(ctx context.Context, w io.Writer, c *graph.Client, q, teamID string, asJSON bool, cache *idcache.Cache, origID bool) error {
	ql := strings.ToLower(q)

	// Expand short team ID via cache if needed.
	if strings.HasPrefix(teamID, "team:") {
		teamID = strings.TrimPrefix(teamID, "team:")
	}
	if idcache.IsShortID(teamID) && cache != nil {
		if entry, err := cache.Resolve(teamID, idcache.KindTeam); err == nil {
			teamID = entry.NativeID
		}
	}

	type hit struct {
		teamID string
		ch     graph.Channel
	}

	var hits []hit

	if teamID != "" {
		channels, err := graph.ListChannels(ctx, c, teamID)
		if err != nil {
			return fmt.Errorf("list channels for team %s: %w", teamID, err)
		}
		for _, ch := range channels {
			if strings.Contains(strings.ToLower(ch.DisplayName), ql) {
				hits = append(hits, hit{teamID: teamID, ch: ch})
			}
		}
	} else {
		teams, err := graph.ListTeams(ctx, c)
		if err != nil {
			return fmt.Errorf("list teams: %w", err)
		}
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
			channels, err := graph.ListChannels(ctx, c, t.ID)
			if err != nil {
				// non-fatal: skip teams we cannot read
				continue
			}
			for _, ch := range channels {
				if strings.Contains(strings.ToLower(ch.DisplayName), ql) {
					hits = append(hits, hit{teamID: t.ID, ch: ch})
				}
			}
		}
	}

	for _, h := range hits {
		if cache != nil {
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(h.ch.ID),
				Kind:     idcache.KindChannel,
				NativeID: h.ch.ID,
				Display:  h.ch.DisplayName,
				UPN:      h.teamID,
				LastSeen: time.Now(),
			})
		}
		if asJSON {
			if err := json.NewEncoder(w).Encode(map[string]any{
				"channelId":   h.ch.ID,
				"short_id":    idcache.KindedShortID(idcache.KindChannel, h.ch.ID),
				"displayName": h.ch.DisplayName,
				"teamId":      h.teamID,
				"ref":         "channel:" + idcache.ShortID(h.ch.ID),
			}); err != nil {
				return err
			}
		} else {
			teamRef := idcache.KindedShortID(idcache.KindTeam, h.teamID)
			if origID {
				teamRef = h.teamID
			}
			fmt.Fprintf(w, "%s  (team: %s)\n", h.ch.DisplayName, teamRef)
			fmt.Fprintf(w, "  → teamscli history channel:%s\n", shortRef(h.ch.ID, origID))
		}
	}
	return nil
}

// searchMessages runs a Substrate full-text search and writes results.
// When inRef is non-empty it resolves to a native thread ID used as a client-side
// scope filter — only results whose ConvID matches that thread are emitted.
// The query string is passed verbatim to Substrate (KQL passthrough).
func searchMessages(
	ctx context.Context,
	w io.Writer,
	pc *planea.Client,
	profile string,
	query string,
	inRef string,
	surface string,
	since, before time.Time,
	limit, offset int,
	asJSON, origID bool,
	cache *idcache.Cache,
) error {
	// Resolve --in to a native thread ID for post-filtering.
	var scopeConvID string
	if inRef != "" {
		ref, err := graph.ParseRef(inRef, cache)
		if err != nil {
			return fmt.Errorf("invalid --in reference %q: %w\nRun: teamscli search --in chat:<id> <keywords>", inRef, err)
		}
		switch ref.Kind {
		case graph.RefChat:
			scopeConvID = ref.ChatID
		case graph.RefChannel:
			scopeConvID = ref.ChannelID
		default:
			return fmt.Errorf("--in must be a chat or channel reference (e.g. chat:<id> or team:<t>/channel:<c>)")
		}
	}

	opts := planea.SearchOpts{
		Query:    query,
		From:     offset,
		PageSize: limit,
		Since:    since,
		Before:   before,
	}

	results, err := planea.Search(ctx, pc, profile, opts)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}

	n := 0
	for _, r := range results.Items {
		// --in: post-filter to the scoped conversation.
		if scopeConvID != "" && r.ConvID != scopeConvID {
			continue
		}
		// --surface: post-filter to chat or channel.
		if surface != "" && r.Surface != surface {
			continue
		}

		n++

		// Populate idcache so refs from results can be resolved later.
		if cache != nil && r.ConvID != "" {
			kind := idcache.KindChat
			if r.Surface == "channel" {
				kind = idcache.KindChannel
			}
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(r.ConvID),
				Kind:     kind,
				NativeID: r.ConvID,
				LastSeen: time.Now(),
			})
		}

		ref := r.Ref
		if origID {
			// Substitute native IDs in the ref string.
			if r.Surface == "channel" {
				ref = "channel:" + r.ConvID + ":" + r.MessageID
			} else {
				ref = "chat:" + r.ConvID + ":" + r.MessageID
			}
		}

		if asJSON {
			if err := json.NewEncoder(w).Encode(map[string]any{
				"ref":      ref,
				"surface":  r.Surface,
				"from":     r.From,
				"summary":  r.Summary,
				"dateTime": r.DateTime.UTC().Format(time.RFC3339),
			}); err != nil {
				return err
			}
		} else {
			ts := ""
			if !r.DateTime.IsZero() {
				ts = r.DateTime.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(w, "[%s] %s  %s\n", r.Surface, r.From, ts)
			if r.Summary != "" {
				fmt.Fprintf(w, "  %s\n", r.Summary)
			}
			fmt.Fprintf(w, "  → teamscli read %s\n", ref)
			fmt.Fprintln(w)
		}
	}

	if asJSON {
		pag := map[string]any{
			"has_more": results.HasMore,
			"total":    results.Total,
			"offset":   offset,
			"returned": n,
		}
		if results.HasMore {
			pag["next_offset"] = results.NextOffset
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"_pagination": pag}); err != nil {
			return err
		}
	} else if results.HasMore {
		// Plain-text next-page hint. Reconstruct active flags.
		fmt.Fprintf(w, "— %d of %d results shown. For next page:\n", n, results.Total)
		cmd := fmt.Sprintf("teamscli search %s --cursor %d", shellQuote(query), results.NextOffset)
		if inRef != "" {
			cmd += " --in " + inRef
		}
		if surface != "" {
			cmd += " --surface " + surface
		}
		if limit != 25 {
			cmd += fmt.Sprintf(" --limit %d", limit)
		}
		fmt.Fprintf(w, "  %s\n", cmd)
	}

	return nil
}

// shellQuote returns q wrapped in double-quotes when it contains spaces.
func shellQuote(q string) string {
	if strings.ContainsAny(q, " \t") {
		return `"` + q + `"`
	}
	return q
}

// NewSearchCmd returns the "search" command.
func NewSearchCmd() *cobra.Command {
	var (
		profile   string
		asJSON    bool
		origID    bool
		qUsers    string
		qTeams    string
		qChans    string
		teamID    string
		qChats    string
		inRef     string
		sinceStr  string
		beforeStr string
		limit     int
		cursor    int
		surface   string
	)

	cmd := &cobra.Command{
		Use:   "search [<keywords>...]",
		Short: "Search users, teams, channels, chats, or messages",
		Long: `Search Microsoft Teams.

Without a mode flag, keywords are passed to Substrate full-text search across
all DMs, group chats, and channels you have access to. KQL operators are
passed verbatim to the server:

  from:alice@example.com    filter by sender
  sent:>=2026-01-01         filter by date
  in:channel-name           scope to a channel
  hasattachment:true        messages with attachments
  mentions:me               messages that @-mention you

Use --in to scope results to a single known chat or channel (post-filter).
Use --surface to restrict to chat or channel results only.

Mode flags (--users, --teams, --channels, --chats) use Graph directory search
and do not consume keywords from positional arguments.`,
		Example: `  teamscli search "sprint planning"
  teamscli search "from:bob budget" --since 30d
  teamscli search "deploy" --in chat:ec6c3175
  teamscli search "deploy" --surface channel
  teamscli search "deploy" --json --cursor 25
  teamscli search --users alice@example.com
  teamscli search --chats "trip team"`,
		RunE: func(c *cobra.Command, args []string) error {
			// Count active mode flags; they are mutually exclusive.
			modeCount := 0
			if qUsers != "" {
				modeCount++
			}
			if qTeams != "" {
				modeCount++
			}
			if qChans != "" {
				modeCount++
			}
			if qChats != "" {
				modeCount++
			}

			if modeCount > 1 {
				return fmt.Errorf("--users, --teams, --channels, and --chats are mutually exclusive; specify only one")
			}
			if modeCount == 0 && len(args) == 0 && inRef == "" {
				return c.Help()
			}
			if modeCount == 0 && len(args) == 0 {
				return fmt.Errorf("provide at least one keyword to search messages, or use a mode flag (--users, --teams, --channels, --chats)")
			}

			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			// Directory-search modes use Graph only.
			if modeCount > 0 {
				client, err := graph.NewClient(profile)
				if err != nil {
					return err
				}
				cache := cacheFor(profile)
				ctx := context.Background()
				w := c.OutOrStdout()
				switch {
				case qUsers != "":
					return searchUsers(ctx, w, client, qUsers, asJSON, cache, origID)
				case qTeams != "":
					return searchTeams(ctx, w, client, qTeams, asJSON, cache, origID)
				case qChans != "":
					return searchChannels(ctx, w, client, qChans, teamID, asJSON, cache, origID)
				default: // qChats
					return searchChats(ctx, w, client, qChats, asJSON, cache, origID, profile)
				}
			}

			// Full-text message search via Substrate.
			var since, before time.Time
			if sinceStr != "" {
				t, err := graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("--since: %w", err)
				}
				since = t
			}
			if beforeStr != "" {
				t, err := graph.ParseDateFlag(beforeStr)
				if err != nil {
					return fmt.Errorf("--before: %w", err)
				}
				before = t
			}
			if surface != "" && surface != "chat" && surface != "channel" {
				return fmt.Errorf("--surface must be 'chat' or 'channel'")
			}

			pageSize := limit
			if pageSize <= 0 {
				pageSize = 25
			}

			pc := planea.NewClient(profile)
			cache := cacheFor(profile)
			return searchMessages(
				context.Background(),
				c.OutOrStdout(),
				pc,
				profile,
				strings.Join(args, " "),
				inRef,
				surface,
				since, before,
				pageSize, cursor,
				asJSON, origID,
				cache,
			)
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON output")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().StringVar(&qUsers, "users", "", "search users/people by name or email")
	cmd.Flags().StringVar(&qTeams, "teams", "", "search teams by display name")
	cmd.Flags().StringVar(&qChans, "channels", "", "search channels by display name")
	cmd.Flags().StringVar(&teamID, "team", "", "restrict --channels search to a specific team ID or short team ID")
	cmd.Flags().StringVar(&qChats, "chats", "", "search chats by display name or topic")
	cmd.Flags().StringVar(&inRef, "in", "", "scope message search to a specific chat or channel ref (e.g. chat:<id>)")
	cmd.Flags().StringVar(&sinceStr, "since", "", "only show results on or after this date (YYYY-MM-DD, Nd, today, etc.)")
	cmd.Flags().StringVar(&beforeStr, "before", "", "only show results on or before this date")
	cmd.Flags().IntVar(&limit, "limit", 25, "maximum number of results per page (default 25, server max ~50)")
	cmd.Flags().IntVar(&cursor, "cursor", 0, "pagination offset for next page (from a previous --json response)")
	cmd.Flags().StringVar(&surface, "surface", "", "restrict to 'chat' or 'channel' results")

	return cmd
}
