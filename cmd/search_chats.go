package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/planea"
)

// listAllConversations is the function used to fetch Plane A conversations.
// Tests may replace it to inject stubs without any interface plumbing.
var listAllConversations = planea.ListAllConversations

// listGraphChats is the function used to fetch Graph chats (fallback path).
// Tests may replace it to inject a stub.
var listGraphChats = func(ctx context.Context, c *graph.Client) ([]graph.Chat, error) {
	chats, _, err := graph.ListChats(ctx, c, "", time.Time{}, "")
	return chats, err
}

// searchChats prints chats (including meeting chats) whose display name,
// topic, or any member name contains q (case-insensitive), most recent first,
// at most limit of them (limit <= 0 means all).
//
// Strategy:
//  1. Try Plane A full-scan (all conversations, not just the most recent 20).
//  2. On ErrPlaneANotAvailable (or any error), fall back to the Graph single-page
//     scan and emit a warning to stderr so the degradation is visible.
func searchChats(ctx context.Context, w io.Writer, c *graph.Client, q string, limit int,
	asJSON bool, cache *idcache.Cache, origID bool, profile string) error {

	ql := strings.ToLower(q)

	pc := planea.NewClient(profile)
	convs, err := listAllConversations(ctx, pc, profile)
	if err == nil {
		return searchChatsPlaneA(w, ql, q, limit, asJSON, cache, origID, convs)
	}

	// Plane A unavailable or errored — fall back to Graph with a warning.
	if !errors.Is(err, planea.ErrPlaneANotAvailable) {
		fmt.Fprintf(w, "[stderr] searchChats: Plane A error (%v); falling back to Graph (limited to 20 most-recent chats)\n", err)
	} else {
		fmt.Fprintf(w, "[stderr] searchChats: Plane A unavailable (%v); falling back to Graph (limited to 20 most-recent chats)\n", err)
	}

	return searchChatsGraph(ctx, w, c, ql, q, limit, asJSON, cache, origID)
}

// convDisplayName returns a human-readable label for a Plane A Conversation.
// Topic first; for 1:1 chats falls back to resolved member display names from
// cache; finally falls back to the conversation ID.
func convDisplayName(conv planea.Conversation, cache *idcache.Cache) string {
	if conv.Topic != "" {
		return conv.Topic
	}
	// Try to resolve member display names from the id cache.
	if cache != nil && len(conv.MemberMRIs) > 0 {
		names := make([]string, 0, len(conv.MemberMRIs))
		for _, mri := range conv.MemberMRIs {
			guid := mriToGUID(mri)
			if entry, err := cache.ResolveNative(guid, idcache.KindUser); err == nil && entry.Display != "" {
				names = append(names, entry.Display)
			}
		}
		if len(names) > 0 {
			// Cap at 3 for display (matches graph.ChatDisplayName behaviour).
			if len(names) > 3 {
				names = names[:3]
			}
			return strings.Join(names, ", ")
		}
	}
	return conv.ID
}

// convHaystack builds the full search haystack for a Plane A Conversation.
// Includes topic and all resolvable member display names.
func convHaystack(conv planea.Conversation, cache *idcache.Cache) string {
	parts := make([]string, 0, 4)
	parts = append(parts, conv.Topic)
	if cache != nil {
		for _, mri := range conv.MemberMRIs {
			guid := mriToGUID(mri)
			if entry, err := cache.ResolveNative(guid, idcache.KindUser); err == nil && entry.Display != "" {
				parts = append(parts, entry.Display)
			}
			// Also try UPN match
			if entry, err := cache.ResolveNative(guid, idcache.KindUser); err == nil && entry.UPN != "" {
				parts = append(parts, entry.UPN)
			}
		}
	}
	return strings.ToLower(strings.Join(parts, "\x00"))
}

// mriToGUID strips the "8:orgid:" prefix from a Plane A MRI to get the bare
// Graph user GUID used as native_id in the idcache.
func mriToGUID(mri string) string {
	return strings.TrimPrefix(mri, "8:orgid:")
}

func searchChatsPlaneA(
	w io.Writer,
	ql, q string,
	limit int,
	asJSON bool,
	cache *idcache.Cache,
	origID bool,
	convs []planea.Conversation,
) error {
	type match struct {
		conv planea.Conversation
		name string
	}
	var matches []match
	scanned := len(convs)

	for _, conv := range convs {
		name := convDisplayName(conv, cache)

		// Warm the cache for every conversation seen, not just matches.
		if cache != nil {
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(conv.ID),
				Kind:     idcache.KindChat,
				NativeID: conv.ID,
				Display:  name,
				LastSeen: time.Now(),
			})
		}

		if strings.Contains(convHaystack(conv, cache), ql) {
			matches = append(matches, match{conv, name})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].conv.LastMessage.After(matches[j].conv.LastMessage)
	})
	matched := len(matches)
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}

	for _, m := range matches {
		conv, name := m.conv, m.name
		if asJSON {
			if err := json.NewEncoder(w).Encode(map[string]any{
				"id":          conv.ID,
				"short_id":    idcache.KindedShortID(idcache.KindChat, conv.ID),
				"displayName": name,
				"chatType":    conv.ProductType,
				"ref":         idcache.KindedShortID(idcache.KindChat, conv.ID),
			}); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(w, "%s  (%s)\n", name, conv.ProductType)
			fmt.Fprintf(w, "  → teamscli history chat:%s\n", shortRef(conv.ID, origID))
		}
	}

	if matched == 0 {
		if asJSON {
			return json.NewEncoder(w).Encode(map[string]any{
				"_meta": map[string]any{
					"matched": 0,
					"scanned": scanned,
					"source":  "planea",
				},
			})
		}
		fmt.Fprintf(w, "no chats match %q (%d searched)\n", q, scanned)
		return nil
	}
	if len(matches) < matched {
		if asJSON {
			return json.NewEncoder(w).Encode(map[string]any{
				"_meta": map[string]any{
					"matched": matched,
					"shown":   len(matches),
					"scanned": scanned,
					"source":  "planea",
				},
			})
		}
		fmt.Fprintf(w, "— %d of %d matching chats shown (most recent first); narrow the query or raise --limit\n", len(matches), matched)
	}
	return nil
}

func searchChatsGraph(
	ctx context.Context,
	w io.Writer,
	c *graph.Client,
	ql, q string,
	limit int,
	asJSON bool,
	cache *idcache.Cache,
	origID bool,
) error {
	chats, err := listGraphChats(ctx, c)
	if err != nil {
		return fmt.Errorf("list chats: %w", err)
	}

	matched := 0
	for _, ch := range chats {
		haystack := graph.ChatSearchHaystack(ch)
		if !strings.Contains(haystack, ql) {
			continue
		}
		if limit > 0 && matched == limit {
			break
		}
		matched++

		name := graph.ChatDisplayName(ch)
		if cache != nil {
			cache.UpsertSilent(idcache.Entry{
				ShortID:  idcache.ShortID(ch.ID),
				Kind:     idcache.KindChat,
				NativeID: ch.ID,
				Display:  name,
				LastSeen: time.Now(),
			})
		}

		if asJSON {
			if err := json.NewEncoder(w).Encode(map[string]any{
				"id":          ch.ID,
				"short_id":    idcache.KindedShortID(idcache.KindChat, ch.ID),
				"displayName": name,
				"chatType":    ch.ChatType,
				"ref":         idcache.KindedShortID(idcache.KindChat, ch.ID),
			}); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(w, "%s  (%s)\n", name, ch.ChatType)
			fmt.Fprintf(w, "  → teamscli history chat:%s\n", shortRef(ch.ID, origID))
		}
	}

	if matched == 0 {
		if asJSON {
			return json.NewEncoder(w).Encode(map[string]any{
				"_meta": map[string]any{
					"matched": 0,
					"scanned": len(chats),
					"source":  "graph",
				},
			})
		}
		fmt.Fprintf(w, "no chats match %q (%d searched)\n", q, len(chats))
	}
	return nil
}
