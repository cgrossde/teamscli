package cmd

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/planea"
)

func stubUserSources(
	t *testing.T,
	graphUsers []graph.User,
	graphErr error,
	planeUsers []planea.UserSearchHit,
	planeErr error,
) {
	t.Helper()
	oldGraph := searchGraphUsers
	oldPlane := searchPlaneAUsers
	searchGraphUsers = func(context.Context, *graph.Client, string, int) ([]graph.User, error) {
		return graphUsers, graphErr
	}
	searchPlaneAUsers = func(context.Context, string, string) ([]planea.UserSearchHit, error) {
		return planeUsers, planeErr
	}
	t.Cleanup(func() {
		searchGraphUsers = oldGraph
		searchPlaneAUsers = oldPlane
	})
}

func TestLookupUsers_MergeOrderDedupAndEnrichment(t *testing.T) {
	stubUserSources(t,
		[]graph.User{
			{ID: "shared", DisplayName: "Graph Shared", UserPrincipalName: "shared@contoso.com", Mail: "shared@contoso.com", JobTitle: "Engineer"},
			{ID: "graph", DisplayName: "Graph Only", UserPrincipalName: "graph@contoso.com"},
		}, nil,
		[]planea.UserSearchHit{
			{ObjectID: "shared", ObjectType: "User", DisplayName: "Plane Shared", UserPrincipalName: "shared@contoso.com", Department: "Platform"},
			{ObjectID: "plane", ObjectType: "User", DisplayName: "Plane Only", UserPrincipalName: "plane@contoso.com"},
			{ObjectID: "missing-upn", ObjectType: "User", DisplayName: "Unusable"},
		}, nil,
	)

	got, err := lookupUsers(context.Background(), nil, "work", "shared", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != "shared" || got[1].ID != "plane" || got[2].ID != "graph" {
		t.Fatalf("order = %+v", got)
	}
	if got[0].DisplayName != "Plane Shared" || got[0].JobTitle != "Engineer" || got[0].Department != "Platform" {
		t.Errorf("shared hit not merged: %+v", got[0])
	}
}

func TestLookupUsers_GraphOnlyHitsDoNotDisplacePlaneAWithinRank(t *testing.T) {
	planeUsers := make([]planea.UserSearchHit, 10)
	for i := range planeUsers {
		planeUsers[i] = planea.UserSearchHit{
			ObjectID:          fmt.Sprintf("plane-%d", i),
			ObjectType:        "User",
			DisplayName:       fmt.Sprintf("Jones, Person%d", i),
			UserPrincipalName: fmt.Sprintf("person%d.jones@contoso.com", i),
		}
	}
	stubUserSources(t,
		[]graph.User{{ID: "graph", DisplayName: "Bob Jones", UserPrincipalName: "bob.jones@contoso.com"}}, nil,
		planeUsers, nil,
	)

	got, err := lookupUsers(context.Background(), nil, "work", "Jones", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 || got[0].ID != "plane-0" || got[9].ID != "plane-9" {
		t.Fatalf("got %+v, want the 10 searchV2 hits", got)
	}
}

func TestLookupUsers_WholeWordMatchesRankAboveSubstringMatches(t *testing.T) {
	stubUserSources(t,
		[]graph.User{{ID: "graph-smith", DisplayName: "Smith, Bob", UserPrincipalName: "bob.smith@contoso.com"}}, nil,
		[]planea.UserSearchHit{
			{ObjectID: "smithson", ObjectType: "User", DisplayName: "Smithson, Carol", UserPrincipalName: "carol.smithson@contoso.com"},
			{ObjectID: "by-mail", ObjectType: "User", DisplayName: "Chen, Dana", UserPrincipalName: "dana.smith@contoso.com"},
			{ObjectID: "plane-smith", ObjectType: "User", DisplayName: "Smith, Alice", UserPrincipalName: "alice.smith@contoso.com"},
		}, nil,
	)

	got, err := lookupUsers(context.Background(), nil, "work", "smith", 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, u := range got {
		ids = append(ids, u.ID)
	}
	want := []string{"by-mail", "plane-smith", "graph-smith", "smithson"}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
}

func TestLookupUsers_PlaneATimeoutReturnsGraph(t *testing.T) {
	old := planeALookupTimeout
	planeALookupTimeout = 10 * time.Millisecond
	t.Cleanup(func() { planeALookupTimeout = old })

	want := []graph.User{{ID: "graph", DisplayName: "Alice Smith", UserPrincipalName: "alice.smith@contoso.com"}}
	stubUserSources(t, want, nil, nil, nil)
	searchPlaneAUsers = func(ctx context.Context, _, _ string) ([]planea.UserSearchHit, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	got, err := lookupUsers(context.Background(), nil, "work", "Alice", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "graph" {
		t.Fatalf("got %+v", got)
	}
}

func TestLookupUsers_NoisyPlaneAStillReturnsGraphSubjectFirst(t *testing.T) {
	planeUsers := make([]planea.UserSearchHit, 12)
	for i := range planeUsers {
		planeUsers[i] = planea.UserSearchHit{
			ObjectID:          fmt.Sprintf("wrong-%d", i),
			ObjectType:        "User",
			DisplayName:       fmt.Sprintf("Unrelated %d", i),
			UserPrincipalName: fmt.Sprintf("unrelated%d@contoso.com", i),
		}
	}
	subject := graph.User{ID: "subject", DisplayName: "Strauß, Alice", UserPrincipalName: "alice.strauss@contoso.com"}
	stubUserSources(t, []graph.User{subject}, nil, planeUsers, nil)

	got, err := lookupUsers(context.Background(), nil, "work", "strauß, alice ", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 || got[0].ID != "subject" {
		t.Fatalf("got %+v, want Graph subject first and 10 results", got)
	}
}

func TestLookupUsers_GraphOnlyWhenPlaneAUnavailable(t *testing.T) {
	want := []graph.User{{ID: "graph", DisplayName: "Alice Smith", UserPrincipalName: "alice.smith@contoso.com"}}
	stubUserSources(t, want, nil, nil, fmt.Errorf("%w: expired", planea.ErrPlaneANotAvailable))
	got, err := lookupUsers(context.Background(), nil, "work", "Alice", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "graph" {
		t.Fatalf("got %+v", got)
	}
}

func TestLookupUsers_ReturnsGraphErrorWhenBothFail(t *testing.T) {
	graphErr := errors.New("Graph unavailable")
	stubUserSources(t, nil, graphErr, nil, planea.ErrPlaneANotAvailable)
	_, err := lookupUsers(context.Background(), nil, "work", "Alice", 10)
	if !errors.Is(err, graphErr) {
		t.Fatalf("got %v, want wrapped Graph error", err)
	}
}
