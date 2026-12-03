package planea

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchUsers_FiltersNonUsers(t *testing.T) {
	var gotQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotQuery); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"value":[
			{"objectId":"u1","objectType":"User","displayName":"Alice Smith","userPrincipalName":"alice.smith@contoso.com","email":"alice.smith@contoso.com"},
			{"objectId":"g1","objectType":"Group","displayName":"Alice Project"},
			{"objectId":"b1","objectType":"Bot","displayName":"Alice Bot"}
		]}`))
	}))
	defer ts.Close()

	users, err := SearchUsers(context.Background(), testConvClient(ts), "emea", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "Alice" {
		t.Errorf("request body = %q, want Alice", gotQuery)
	}
	if len(users) != 1 || users[0].ObjectID != "u1" {
		t.Fatalf("got %+v, want only user u1", users)
	}
}
