package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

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

// lookupUsers searches Graph and Plane A concurrently, then merges by object
// ID. Shared hits keep Plane A ranking and gain Graph-only fields. Graph-only
// hits precede Plane-A-only hits: searchV2 can confidently return unrelated
// people for name forms such as "Surname, Givenname", while Graph finds the
// requested subject.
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
		planeUsers, planeErr = searchPlaneAUsers(ctx, profile, query)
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

	graphByID := make(map[string]graph.User, len(graphUsers))
	for _, u := range graphUsers {
		if u.ID != "" {
			graphByID[u.ID] = u
		}
	}

	planeMapped := make([]graph.User, 0, len(planeUsers))
	planeIDs := make(map[string]struct{}, len(planeUsers))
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
		planeIDs[u.ID] = struct{}{}
		planeMapped = append(planeMapped, u)
	}

	out := make([]graph.User, 0, min(limit, len(graphUsers)+len(planeMapped)))
	appendUser := func(u graph.User) {
		if len(out) < limit {
			out = append(out, u)
		}
	}
	// Shared hits, in searchV2 order.
	for _, u := range planeMapped {
		if _, shared := graphByID[u.ID]; shared {
			appendUser(u)
		}
	}
	// Remaining Graph hits: protects exact Graph matches from noisy searchV2.
	for _, u := range graphUsers {
		if _, shared := planeIDs[u.ID]; !shared && u.ID != "" && u.UserPrincipalName != "" {
			appendUser(u)
		}
	}
	// Remaining searchV2 hits.
	for _, u := range planeMapped {
		if _, shared := graphByID[u.ID]; !shared {
			appendUser(u)
		}
	}
	return out, nil
}
