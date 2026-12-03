package cmd

import (
	"context"
	"errors"
	"fmt"
	"testing"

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
	if len(got) != 3 || got[0].ID != "shared" || got[1].ID != "graph" || got[2].ID != "plane" {
		t.Fatalf("order = %+v", got)
	}
	if got[0].DisplayName != "Plane Shared" || got[0].JobTitle != "Engineer" || got[0].Department != "Platform" {
		t.Errorf("shared hit not merged: %+v", got[0])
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
	subject := graph.User{ID: "subject", DisplayName: "Groß, Alice", UserPrincipalName: "alice.gross@contoso.com"}
	stubUserSources(t, []graph.User{subject}, nil, planeUsers, nil)

	got, err := lookupUsers(context.Background(), nil, "work", "Groß, Alice", 10)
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
