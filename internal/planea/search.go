package planea

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/idcache"
)

// SearchResult is one hit returned by Substrate full-text search.
type SearchResult struct {
	Ref       string    // teamscli ref: "chat:<short>:<msgId>" or "channel:<short>:<msgId>"
	Surface   string    // "chat" | "channel"
	From      string    // "Display Name (email@…)" or display name only
	Summary   string    // HTML-stripped hit snippet
	DateTime  time.Time
	ConvID    string // native ClientConversationId (stripped of ;messageid=… suffix)
	MessageID string // native InternetMessageId
}

// SearchOpts controls a Substrate search request.
type SearchOpts struct {
	Query    string    // verbatim KQL; AND NOT filter is appended by Search
	From     int       // pagination offset (0-based)
	PageSize int       // default 25 when <=0
	Since    time.Time // client-side post-filter
	Before   time.Time // client-side post-filter
}

// SearchResults is the result of one Search call.
type SearchResults struct {
	Items      []SearchResult
	Total      int
	HasMore    bool
	NextOffset int // From + len(Items)
}

// ── wire types ──────────────────────────────────────────────────────────────

type searchRequest struct {
	EntityRequests []searchEntityRequest `json:"entityRequests"`
	CVID           string               `json:"cvid"`
	LogicalID      string               `json:"logicalId"`
	Scenario       searchScenario       `json:"scenario"`
	Timezone       string               `json:"timezone"`
}

type searchEntityRequest struct {
	EntityType     string      `json:"entityType"`
	ContentSources []string    `json:"contentSources"`
	Query          searchQuery `json:"query"`
	From           int         `json:"from"`
	Size           int         `json:"size"`
}

type searchQuery struct {
	QueryString        string `json:"queryString"`
	DisplayQueryString string `json:"displayQueryString"`
}

type searchScenario struct {
	Name       string              `json:"Name"`
	Dimensions []searchDimension   `json:"Dimensions"`
}

type searchDimension struct {
	DimensionName  string `json:"DimensionName"`
	DimensionValue string `json:"DimensionValue"`
}

// ── response wire types ──────────────────────────────────────────────────────

type searchResponse struct {
	EntitySets []searchEntitySet `json:"EntitySets"`
}

type searchEntitySet struct {
	ResultSets []searchResultSet `json:"ResultSets"`
}

type searchResultSet struct {
	Results              []searchHit `json:"Results"`
	Total                int         `json:"Total"`
	MoreResultsAvailable bool        `json:"MoreResultsAvailable"`
}

type searchHit struct {
	HitHighlightedSummary string       `json:"HitHighlightedSummary"`
	Source                searchSource `json:"Source"`
}

type searchSource struct {
	From struct {
		EmailAddress struct {
			Name    string `json:"Name"`
			Address string `json:"Address"`
		} `json:"EmailAddress"`
	} `json:"From"`
	DateTimeSent         string `json:"DateTimeSent"`
	ClientConversationId string `json:"ClientConversationId"`
	InternetMessageId    string `json:"InternetMessageId"`
}

// ── helpers ──────────────────────────────────────────────────────────────────

// newSearchUUID returns a RFC 4122 v4 UUID string.
func newSearchUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// stripHTML removes all HTML tags from s by scanning byte by byte.
// It handles <em>, </em>, <a href="…">, </a>, <span>, etc.
// No allocations beyond the result builder.
func stripHTML(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inTag := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '<' {
			inTag = true
			continue
		}
		if c == '>' {
			inTag = false
			continue
		}
		if !inTag {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// isChannelThread reports whether a native thread ID is a channel thread.
// Teams channel threads end with @thread.tacv2 or @thread.skype.
func isChannelThread(id string) bool {
	return strings.HasSuffix(id, "@thread.tacv2") || strings.HasSuffix(id, "@thread.skype")
}

// cleanConvID strips the ";messageid=<id>" suffix Teams sometimes appends to
// ClientConversationId for reply messages.
func cleanConvID(id string) string {
	if i := strings.Index(id, ";messageid="); i >= 0 {
		return id[:i]
	}
	return id
}

// formatFrom builds a human-readable sender string.
func formatFrom(name, addr string) string {
	if name == "" {
		return addr
	}
	if addr == "" {
		return name
	}
	return name + " (" + addr + ")"
}

// ── Search ───────────────────────────────────────────────────────────────────

const searchPath = "/searchservice/api/v2/query"

// Search executes a Substrate full-text search for Teams messages.
func Search(ctx context.Context, c *Client, profile string, opts SearchOpts) (SearchResults, error) {
	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 25
	}

	qs := opts.Query
	if qs == "" {
		qs = "*"
	}
	fullQuery := qs + " AND NOT (isClientSoftDeleted:TRUE)"

	req := searchRequest{
		EntityRequests: []searchEntityRequest{
			{
				EntityType:     "Message",
				ContentSources: []string{"Teams"},
				Query: searchQuery{
					QueryString:        fullQuery,
					DisplayQueryString: qs,
				},
				From: opts.From,
				Size: pageSize,
			},
		},
		CVID:      newSearchUUID(),
		LogicalID: newSearchUUID(),
		Scenario: searchScenario{
			Name: "powerbar",
			Dimensions: []searchDimension{
				{DimensionName: "QueryType", DimensionValue: "Messages"},
				{DimensionName: "FormFactor", DimensionValue: "general.web.reactSearch"},
			},
		},
		Timezone: "UTC",
	}

	raw, err := c.doRaw(ctx, "POST", searchPath, req)
	if err != nil {
		return SearchResults{}, fmt.Errorf("substrate search: %w", err)
	}

	var resp searchResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return SearchResults{}, fmt.Errorf("decode substrate search response: %w", err)
	}

	if len(resp.EntitySets) == 0 || len(resp.EntitySets[0].ResultSets) == 0 {
		return SearchResults{}, nil
	}

	rs := resp.EntitySets[0].ResultSets[0]

	items := make([]SearchResult, 0, len(rs.Results))
	for _, hit := range rs.Results {
		src := hit.Source

		// Parse timestamp.
		var dt time.Time
		if src.DateTimeSent != "" {
			dt, _ = time.Parse(time.RFC3339, src.DateTimeSent)
			if dt.IsZero() {
				// Fallback: try without timezone suffix.
				dt, _ = time.Parse("2006-01-02T15:04:05", src.DateTimeSent)
			}
		}

		// Client-side time window filter.
		if !opts.Since.IsZero() && dt.Before(opts.Since) {
			continue
		}
		if !opts.Before.IsZero() && !dt.Before(opts.Before) {
			continue
		}

		threadID := cleanConvID(src.ClientConversationId)
		msgID := src.InternetMessageId

		var ref, surface string
		if isChannelThread(threadID) {
			surface = "channel"
			ref = "channel:" + idcache.ShortID(threadID) + ":" + msgID
		} else {
			surface = "chat"
			ref = "chat:" + idcache.ShortID(threadID) + ":" + msgID
		}

		ea := src.From.EmailAddress
		items = append(items, SearchResult{
			Ref:       ref,
			Surface:   surface,
			From:      formatFrom(ea.Name, ea.Address),
			Summary:   stripHTML(hit.HitHighlightedSummary),
			DateTime:  dt,
			ConvID:    threadID,
			MessageID: msgID,
		})
	}

	nextOffset := opts.From + len(items)
	return SearchResults{
		Items:      items,
		Total:      rs.Total,
		HasMore:    rs.MoreResultsAvailable,
		NextOffset: nextOffset,
	}, nil
}
