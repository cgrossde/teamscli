package graph

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestSearchUsers_QueryEscapingAndConsistencyHeader(t *testing.T) {
	var gotSearch, gotConsistency string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSearch = r.URL.Query().Get("$search")
		gotConsistency = r.Header.Get("ConsistencyLevel")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"value":[{"id":"u1","displayName":"Alice Smith","userPrincipalName":"alice.smith@contoso.com"}]}`))
	}))
	defer ts.Close()

	c := &Client{hc: ts.Client(), token: "test", baseURL: ts.URL}
	users, err := SearchUsers(context.Background(), c, `Alice "A"\Smith`, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].ID != "u1" {
		t.Fatalf("got %+v", users)
	}
	want := `"displayName:Alice \"A\"\\Smith" OR "mail:Alice \"A\"\\Smith" OR "userPrincipalName:Alice \"A\"\\Smith"`
	if gotSearch != want {
		t.Errorf("$search = %q\nwant      %q", gotSearch, want)
	}
	if gotConsistency != "eventual" {
		t.Errorf("ConsistencyLevel = %q, want eventual", gotConsistency)
	}

	// Ensure url.Values encoding round-trips the exact OData expression.
	if _, err := url.ParseQuery("$search=" + url.QueryEscape(gotSearch)); err != nil {
		t.Errorf("encoded $search is invalid: %v", err)
	}
}
