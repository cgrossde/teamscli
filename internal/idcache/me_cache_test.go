package idcache

import (
	"os"
	"testing"
	"time"
)

func openTestCache(t *testing.T) *Cache {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "ids-*.db")
	if err != nil {
		t.Fatalf("temp db: %v", err)
	}
	f.Close()

	db, err := openDB(f.Name())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return &Cache{db: db}
}

func TestGetCachedMe_MissOnEmpty(t *testing.T) {
	c := openTestCache(t)
	got, err := c.GetCachedMe()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil on empty cache, got %+v", got)
	}
}

func TestSetAndGetCachedMe_RoundTrip(t *testing.T) {
	c := openTestCache(t)

	want := CachedMe{
		ID:                "aad-guid-123",
		DisplayName:       "Alice Example",
		UserPrincipalName: "alice@example.com",
		Mail:              "alice@example.com",
		JobTitle:          "Engineer",
	}
	if err := c.SetCachedMe(want); err != nil {
		t.Fatalf("SetCachedMe: %v", err)
	}

	got, err := c.GetCachedMe()
	if err != nil {
		t.Fatalf("GetCachedMe: %v", err)
	}
	if got == nil {
		t.Fatal("expected non-nil result after Set")
	}
	if got.ID != want.ID {
		t.Errorf("ID: got %q, want %q", got.ID, want.ID)
	}
	if got.DisplayName != want.DisplayName {
		t.Errorf("DisplayName: got %q, want %q", got.DisplayName, want.DisplayName)
	}
	if got.UserPrincipalName != want.UserPrincipalName {
		t.Errorf("UPN: got %q, want %q", got.UserPrincipalName, want.UserPrincipalName)
	}
}

func TestGetCachedMe_InMemoryHitSkipsDB(t *testing.T) {
	c := openTestCache(t)

	want := CachedMe{
		ID:          "in-mem-id",
		DisplayName: "Bob",
	}
	if err := c.SetCachedMe(want); err != nil {
		t.Fatalf("SetCachedMe: %v", err)
	}

	// Corrupt the DB record to prove the second read comes from memory.
	if _, err := c.db.Exec(`UPDATE me_cache SET payload = 'bad-json'`); err != nil {
		t.Fatalf("corrupt: %v", err)
	}

	got, err := c.GetCachedMe()
	if err != nil {
		t.Fatalf("GetCachedMe after corrupt: %v", err)
	}
	if got == nil || got.ID != want.ID {
		t.Fatalf("expected in-memory hit, got %+v", got)
	}
}

func TestGetCachedMe_StaleEntryReturnsNil(t *testing.T) {
	c := openTestCache(t)

	me := CachedMe{ID: "stale-id", DisplayName: "Old"}
	if err := c.SetCachedMe(me); err != nil {
		t.Fatalf("SetCachedMe: %v", err)
	}

	// Force the DB record to appear ancient, and clear the in-memory copy.
	past := time.Now().Add(-(meTTL + time.Minute)).Unix()
	if _, err := c.db.Exec(`UPDATE me_cache SET saved = ?`, past); err != nil {
		t.Fatalf("backdating: %v", err)
	}
	c.mu.Lock()
	c.cachedMe = nil
	c.mu.Unlock()

	got, err := c.GetCachedMe()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil for stale entry, got %+v", got)
	}
}

func TestSetCachedMe_OverwritesPreviousEntry(t *testing.T) {
	c := openTestCache(t)

	first := CachedMe{ID: "first", DisplayName: "First"}
	second := CachedMe{ID: "second", DisplayName: "Second"}

	if err := c.SetCachedMe(first); err != nil {
		t.Fatalf("first Set: %v", err)
	}
	if err := c.SetCachedMe(second); err != nil {
		t.Fatalf("second Set: %v", err)
	}

	got, err := c.GetCachedMe()
	if err != nil {
		t.Fatalf("GetCachedMe: %v", err)
	}
	if got == nil || got.ID != second.ID {
		t.Fatalf("expected second entry, got %+v", got)
	}
}
