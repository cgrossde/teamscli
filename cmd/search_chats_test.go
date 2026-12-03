package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/planea"
)

// openTestCache creates a temporary idcache backed by a SQLite file in
// t.TempDir(), bypassing the profile→path mapping used by idcache.Open.
func openTestCache(t *testing.T) *idcache.Cache {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Use the test name as profile to avoid the in-process singleton colliding
	// across parallel or sequential tests that each call t.Setenv("HOME", ...).
	c, err := idcache.Open("cache-" + strings.ReplaceAll(t.Name(), "/", "-"))
	if err != nil {
		t.Fatalf("idcache.Open: %v", err)
	}
	return c
}

// testConversations returns three canned Plane A conversations (new struct shape).
// The first matches on topic; the others do not.
func testConversations() []planea.Conversation {
	return []planea.Conversation{
		{
			// Matches by topic.
			ID:          "19:chat-match@thread.v2",
			ProductType: "Chat",
			Topic:       "Gilbert Project",
		},
		{
			ID:          "19:chat-nope@thread.v2",
			ProductType: "Chat",
			Topic:       "Unrelated",
		},
		{
			// 1:1 chat — matches by MRI resolved from idcache.
			ID:          "19:uid3-guid_myuid@unq.gbl.spaces",
			ProductType: "OneToOneChat",
			Topic:       "",
			MemberMRIs:  []string{"8:orgid:uid3-guid", "8:orgid:myuid"},
		},
	}
}

func TestSearchChats_PlaneAMatch(t *testing.T) {
	orig := listAllConversations
	listAllConversations = func(_ context.Context, _ *planea.Client, _ string) ([]planea.Conversation, error) {
		return testConversations(), nil
	}
	t.Cleanup(func() { listAllConversations = orig })

	cache := openTestCache(t)
	// Pre-populate cache with a user so the 1:1 MRI resolves.
	cache.UpsertSilent(idcache.Entry{
		ShortID:  idcache.ShortID("uid3-guid"),
		Kind:     idcache.KindUser,
		NativeID: "uid3-guid",
		Display:  "Charlie Brown",
		LastSeen: time.Now(),
	})

	var buf bytes.Buffer
	if err := searchChats(context.Background(), &buf, nil, "gilbert", 0, false, cache, false, "test-profile"); err != nil {
		t.Fatalf("searchChats: %v", err)
	}

	out := buf.String()
	// Topic match should appear.
	if !strings.Contains(out, "Gilbert Project") {
		t.Errorf("expected 'Gilbert Project' in output:\n%s", out)
	}
	if strings.Contains(out, "Unrelated") {
		t.Errorf("non-match 'Unrelated' appeared in output:\n%s", out)
	}
	// Drill-down hint must be present.
	if !strings.Contains(out, "→ teamscli history chat:") {
		t.Errorf("missing drill-down hint in output:\n%s", out)
	}

	// Cache must be warm for ALL three conversations (not just the match).
	for _, conv := range testConversations() {
		shortID := idcache.ShortID(conv.ID)
		entry, err := cache.Resolve(shortID, idcache.KindChat)
		if err != nil {
			t.Errorf("cache miss for conv %s (shortID=%s): %v", conv.ID, shortID, err)
			continue
		}
		if entry.NativeID != conv.ID {
			t.Errorf("cache entry NativeID = %q, want %q", entry.NativeID, conv.ID)
		}
	}
}

func TestSearchChats_PlaneAMostRecentFirstWithinLimit(t *testing.T) {
	now := time.Now()
	orig := listAllConversations
	listAllConversations = func(_ context.Context, _ *planea.Client, _ string) ([]planea.Conversation, error) {
		return []planea.Conversation{
			{ID: "19:meeting_old@thread.v2", ProductType: "Meeting", Topic: "Car sync (old)", LastMessage: now.Add(-48 * time.Hour)},
			{ID: "19:meeting_new@thread.v2", ProductType: "Meeting", Topic: "Car sync (new)", LastMessage: now},
			{ID: "19:chat-mid@thread.v2", ProductType: "Chat", Topic: "Car team", LastMessage: now.Add(-time.Hour)},
		}, nil
	}
	t.Cleanup(func() { listAllConversations = orig })

	var buf bytes.Buffer
	if err := searchChats(context.Background(), &buf, nil, "car", 2, false, nil, false, "test-profile"); err != nil {
		t.Fatalf("searchChats: %v", err)
	}
	out := buf.String()
	newIdx, midIdx := strings.Index(out, "Car sync (new)"), strings.Index(out, "Car team")
	if newIdx < 0 || midIdx < 0 || newIdx > midIdx {
		t.Errorf("want newest meeting then chat:\n%s", out)
	}
	if strings.Contains(out, "Car sync (old)") {
		t.Errorf("match beyond --limit shown:\n%s", out)
	}
	if !strings.Contains(out, "2 of 3 matching chats shown") {
		t.Errorf("missing truncation trailer:\n%s", out)
	}
}

func TestSearchChats_PlaneAMemberMatch(t *testing.T) {
	// Verify that a 1:1 chat matches when the other user's display name is in cache.
	orig := listAllConversations
	listAllConversations = func(_ context.Context, _ *planea.Client, _ string) ([]planea.Conversation, error) {
		return []planea.Conversation{
			{
				ID:          "19:johannes-guid_my-guid@unq.gbl.spaces",
				ProductType: "OneToOneChat",
				Topic:       "",
				MemberMRIs:  []string{"8:orgid:johannes-guid", "8:orgid:my-guid"},
			},
		}, nil
	}
	t.Cleanup(func() { listAllConversations = orig })

	cache := openTestCache(t)
	cache.UpsertSilent(idcache.Entry{
		ShortID:  idcache.ShortID("johannes-guid"),
		Kind:     idcache.KindUser,
		NativeID: "johannes-guid",
		Display:  "Kaufmann, Bob",
		LastSeen: time.Now(),
	})

	var buf bytes.Buffer
	if err := searchChats(context.Background(), &buf, nil, "kaufmann", 0, false, cache, false, "test-profile"); err != nil {
		t.Fatalf("searchChats: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "Kaufmann, Bob") {
		t.Errorf("expected 'Kaufmann, Bob' in output:\n%s", out)
	}
	if !strings.Contains(out, "→ teamscli history chat:") {
		t.Errorf("missing drill-down hint in output:\n%s", out)
	}
}

func TestSearchChats_PlaneAFallback(t *testing.T) {
	origConv := listAllConversations
	listAllConversations = func(_ context.Context, _ *planea.Client, _ string) ([]planea.Conversation, error) {
		return nil, planea.ErrPlaneANotAvailable
	}
	t.Cleanup(func() { listAllConversations = origConv })

	origGraph := listGraphChats
	listGraphChats = func(_ context.Context, _ *graph.Client) ([]graph.Chat, error) {
		return []graph.Chat{
			{
				ID:       "19:graph-chat@thread.v2",
				ChatType: "oneOnOne",
				Topic:    "",
				Members: []graph.ChatMember{
					{ID: "m1", DisplayName: "Kaufmann, Bob"},
				},
			},
		}, nil
	}
	t.Cleanup(func() { listGraphChats = origGraph })

	var buf bytes.Buffer
	if err := searchChats(context.Background(), &buf, nil, "kaufmann", 0, false, nil, false, "test-profile"); err != nil {
		t.Fatalf("searchChats: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "Plane A unavailable") {
		t.Errorf("expected Plane A unavailable warning in output:\n%s", out)
	}
	if !strings.Contains(out, "Kaufmann, Bob") {
		t.Errorf("expected Graph result in output:\n%s", out)
	}
}

func TestSearchChats_NoResults_PlainText(t *testing.T) {
	orig := listAllConversations
	listAllConversations = func(_ context.Context, _ *planea.Client, _ string) ([]planea.Conversation, error) {
		return testConversations(), nil
	}
	t.Cleanup(func() { listAllConversations = orig })

	var buf bytes.Buffer
	if err := searchChats(context.Background(), &buf, nil, "xyz-no-such-chat", 0, false, nil, false, "test-profile"); err != nil {
		t.Fatalf("searchChats: %v", err)
	}

	got := buf.String()
	want := `no chats match "xyz-no-such-chat" (3 searched)` + "\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestSearchChats_NoResults_JSON(t *testing.T) {
	orig := listAllConversations
	listAllConversations = func(_ context.Context, _ *planea.Client, _ string) ([]planea.Conversation, error) {
		return testConversations(), nil
	}
	t.Cleanup(func() { listAllConversations = orig })

	var buf bytes.Buffer
	if err := searchChats(context.Background(), &buf, nil, "xyz-no-such-chat", 0, true, nil, false, "test-profile"); err != nil {
		t.Fatalf("searchChats: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 NDJSON line, got %d:\n%s", len(lines), buf.String())
	}

	var obj map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &obj); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, lines[0])
	}

	meta, ok := obj["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("missing _meta key in JSON: %v", obj)
	}
	if meta["matched"] != float64(0) {
		t.Errorf("_meta.matched = %v, want 0", meta["matched"])
	}
	if meta["scanned"] != float64(3) {
		t.Errorf("_meta.scanned = %v, want 3", meta["scanned"])
	}
	if meta["source"] != "planea" {
		t.Errorf("_meta.source = %v, want planea", meta["source"])
	}
}

func TestSearchChats_ErrPlaneANotAvailable_IsSentinel(t *testing.T) {
	wrapped := errors.Join(planea.ErrPlaneANotAvailable, errors.New("extra"))
	if !errors.Is(wrapped, planea.ErrPlaneANotAvailable) {
		t.Error("errors.Is failed for planea.ErrPlaneANotAvailable")
	}
}
