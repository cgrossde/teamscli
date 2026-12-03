package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/planea"
)

var searchGraphUsers = graph.SearchUsers

var searchPlaneAUsers = func(ctx context.Context, profile, query string) ([]planea.UserSearchHit, error) {
	pc := planea.NewClient(profile)
	snapshot, err := planea.NewSnapshotManager(profile, pc).Get(ctx)
	if err != nil {
		return nil, err
	}
	return planea.SearchUsers(ctx, pc, snapshot.Region, query)
}

// planeALookupTimeout bounds the Plane A half of a user lookup, which may wait
// on a headless renewal or another process's Chrome lock. Graph results are
// returned alone when it expires.
var planeALookupTimeout = 10 * time.Second

// lookupUsers searches Graph and Plane A concurrently, then merges by object
// ID. Shared hits keep Plane A ranking and gain Graph-only fields.
//
// Hits are grouped by matchRank (exact, whole-word, other). Within a group
// the order is shared hits in searchV2 order, then searchV2-only, then
// Graph-only. The exact group protects a precisely named subject from
// searchV2, which can confidently rank unrelated people for forms such as
// "Surname, Givenname"; the whole-word group keeps "Smith" above "Smithers".
func lookupUsers(ctx context.Context, gc *graph.Client, profile, query string, limit int) ([]graph.User, error) {
	if limit <= 0 {
		limit = 10
	}

	var graphUsers []graph.User
	var planeUsers []planea.UserSearchHit
	var graphErr, planeErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		graphUsers, graphErr = searchGraphUsers(ctx, gc, query, limit)
	}()
	go func() {
		defer wg.Done()
		pctx, cancel := context.WithTimeout(ctx, planeALookupTimeout)
		defer cancel()
		planeUsers, planeErr = searchPlaneAUsers(pctx, profile, query)
	}()
	wg.Wait()

	if planeErr != nil {
		if errors.Is(planeErr, planea.ErrPlaneANotAvailable) {
			slog.Warn("user lookup: Plane A unavailable; using Graph only", "err", planeErr)
		} else {
			slog.Warn("user lookup: Plane A failed; using Graph only", "err", planeErr)
		}
	}
	if graphErr != nil && planeErr != nil {
		return nil, fmt.Errorf("search users with Graph: %w", graphErr)
	}
	if graphErr != nil {
		slog.Warn("user lookup: Graph failed; using Plane A only", "err", graphErr)
	}

	graphByID := make(map[string]graph.User, len(graphUsers))
	for _, u := range graphUsers {
		if u.ID != "" {
			graphByID[u.ID] = u
		}
	}

	planeMapped := make([]graph.User, 0, len(planeUsers))
	for _, hit := range planeUsers {
		if hit.ObjectID == "" {
			continue
		}
		mail := hit.Email
		if mail == "" {
			mail = hit.Mail
		}
		u := graph.User{
			ID:                hit.ObjectID,
			DisplayName:       hit.DisplayName,
			UserPrincipalName: hit.UserPrincipalName,
			Mail:              mail,
			Department:        hit.Department,
		}
		if gu, ok := graphByID[u.ID]; ok {
			if u.DisplayName == "" {
				u.DisplayName = gu.DisplayName
			}
			if u.UserPrincipalName == "" {
				u.UserPrincipalName = gu.UserPrincipalName
			}
			if u.Mail == "" {
				u.Mail = gu.Mail
			}
			if u.Department == "" {
				u.Department = gu.Department
			}
			u.JobTitle = gu.JobTitle
		}
		if u.UserPrincipalName == "" {
			continue
		}
		planeMapped = append(planeMapped, u)
	}

	type ranked struct {
		user graph.User
		rank int
	}
	merged := make([]ranked, 0, len(graphUsers)+len(planeMapped))
	seen := make(map[string]struct{}, cap(merged))
	queryWords := nameWords(query)
	appendUser := func(u graph.User) {
		if _, dup := seen[u.ID]; dup {
			return
		}
		seen[u.ID] = struct{}{}
		merged = append(merged, ranked{u, matchRank(u, query, queryWords)})
	}
	for _, u := range planeMapped {
		if _, shared := graphByID[u.ID]; shared {
			appendUser(u)
		}
	}
	for _, u := range planeMapped {
		appendUser(u)
	}
	for _, u := range graphUsers {
		if u.ID != "" && u.UserPrincipalName != "" {
			appendUser(u)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].rank < merged[j].rank })

	out := make([]graph.User, 0, min(limit, len(merged)))
	for _, r := range merged[:min(limit, len(merged))] {
		out = append(out, r.user)
	}
	return out, nil
}

// matchRank orders lookup hits: 0 = display name, mail or UPN equals the
// query; 1 = every query word is a whole word of the display name or of the
// mail/UPN local part; 2 = anything else (substring, alias, fuzzy).
func matchRank(u graph.User, query string, queryWords []string) int {
	if exactUserMatch(u, query) {
		return 0
	}
	if len(queryWords) == 0 {
		return 2
	}
	words := nameWords(u.DisplayName)
	for _, addr := range []string{u.Mail, u.UserPrincipalName} {
		local, _, _ := strings.Cut(addr, "@")
		words = append(words, nameWords(local)...)
	}
	for _, q := range queryWords {
		if !slices.Contains(words, q) {
			return 2
		}
	}
	return 1
}

// nameWords lowercases s and splits it on anything that is not a letter or
// digit, so "Smith, Alice" and "alice.smith" both yield {alice, smith}.
func nameWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func exactUserMatch(u graph.User, query string) bool {
	q := strings.TrimSpace(query)
	for _, v := range []string{u.DisplayName, u.Mail, u.UserPrincipalName} {
		if v != "" && strings.EqualFold(strings.TrimSpace(v), q) {
			return true
		}
	}
	return false
}
