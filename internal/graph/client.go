package graph

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/cgrossde/teamscli/internal/idcache"
)

// HTTPError is returned by Client methods when the server responds with a
// non-2xx status. Callers can type-assert to inspect StatusCode directly.
// InnerErrorCode carries Microsoft Graph's error.innerError.code value when
// present (for example "GraphAccessToTranscriptsDisabled").
type HTTPError struct {
	StatusCode     int
	Body           string
	InnerErrorCode string
}

func (e *HTTPError) Error() string {
	if e.InnerErrorCode != "" {
		return fmt.Sprintf("HTTP %d (%s): %s", e.StatusCode, e.InnerErrorCode, e.Body)
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Body)
}

// graphInnerErrorCode extracts error.innerError.code from a Graph error body.
// It returns "" when the body is not a Graph error object or the code is absent.
func graphInnerErrorCode(raw []byte) string {
	var payload struct {
		Error struct {
			InnerError struct {
				Code string `json:"code"`
			} `json:"innerError"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	return payload.Error.InnerError.Code
}

// Client is a thin wrapper around http.Client that injects a Bearer token and
// handles Graph API paging.
type Client struct {
	hc      *http.Client
	token   string
	cache   *idcache.Cache // nil when opened without a profile (tests / one-shot)
	baseURL string         // overrides graphBase when non-empty (tests only)
}

// NewClient creates a Client for the given profile, refreshing credentials
// if necessary. OAuth configuration is resolved from environment variables
// via OAuthConfigFromEnv.
func NewClient(profile string) (*Client, error) {
	tok, err := GetValidToken(OAuthConfigFromEnv(), profile)
	if err != nil {
		return nil, err
	}
	cache, _ := idcache.Open(profile) // best-effort; nil is fine
	return &Client{
		hc:    &http.Client{Timeout: 30 * time.Second},
		token: tok,
		cache: cache,
	}, nil
}

// HasScopes reports whether the client's access token grants every named
// scope. It returns false when the token cannot be decoded, which makes
// callers choose a non-Graph fallback rather than fail.
func (c *Client) HasScopes(scopes ...string) bool {
	granted, err := AccessTokenScopes(c.token)
	if err != nil {
		return false
	}
	for _, scope := range scopes {
		if _, ok := granted[strings.ToLower(scope)]; !ok {
			return false
		}
	}
	return true
}

// PageResult represents a single page from an OData collection endpoint.
type PageResult struct {
	Value    json.RawMessage `json:"value"`
	NextLink string          `json:"@odata.nextLink,omitempty"`
	Count    int             `json:"@odata.count,omitempty"`
}

// fullURL returns url as-is if it already has a scheme; otherwise it prepends
// the Graph API base URL.
func (c *Client) fullURL(path string) string {
	if strings.HasPrefix(path, "http") {
		return path
	}
	base := graphBase
	if c.baseURL != "" {
		base = c.baseURL
	}
	return base + path
}

// do executes an authenticated HTTP request and optionally unmarshals the
// response body into out.
func (c *Client) do(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.fullURL(path), body)
	if err != nil {
		return fmt.Errorf("build request %s %s: %w", method, path, err)
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("graph %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return &HTTPError{
			StatusCode:     resp.StatusCode,
			Body:           snippet,
			InnerErrorCode: graphInnerErrorCode(raw),
		}
	}

	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// Get issues a GET request and JSON-decodes the response into out.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// GetRaw issues a GET request and returns the raw response bytes.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, error) {
	return c.getRaw(ctx, path, "")
}

// GetRawWithAccept issues a GET request with an explicit Accept header and
// returns the raw response bytes. Used for Graph content negotiation where the
// $format query parameter cannot express the desired representation.
func (c *Client) GetRawWithAccept(ctx context.Context, path, accept string) ([]byte, error) {
	return c.getRaw(ctx, path, accept)
}

func (c *Client) getRaw(ctx context.Context, path, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.fullURL(path), nil)
	if err != nil {
		return nil, fmt.Errorf("build request GET %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("graph GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, &HTTPError{
			StatusCode:     resp.StatusCode,
			Body:           snippet,
			InnerErrorCode: graphInnerErrorCode(raw),
		}
	}
	return raw, nil
}

// Post marshals reqBody as JSON and issues a POST request, decoding the
// response into out.
func (c *Client) Post(ctx context.Context, path string, reqBody any, out any) error {
	b, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal request body: %w", err)
	}
	return c.do(ctx, http.MethodPost, path, bytes.NewReader(b), out)
}

// GetPage fetches a single OData page.
func (c *Client) GetPage(ctx context.Context, path string) (PageResult, error) {
	var p PageResult
	if err := c.Get(ctx, path, &p); err != nil {
		return PageResult{}, err
	}
	return p, nil
}

// GetAll follows OData nextLink pagination and accumulates all value elements,
// stopping after 20 pages to avoid runaway fetches.
func (c *Client) GetAll(ctx context.Context, path string) ([]json.RawMessage, error) {
	const maxPages = 20
	var result []json.RawMessage

	next := path
	for range maxPages {
		page, err := c.GetPage(ctx, next)
		if err != nil {
			return nil, err
		}

		// page.Value is a JSON array; decode items individually.
		if len(page.Value) > 0 {
			var items []json.RawMessage
			if err := json.Unmarshal(page.Value, &items); err != nil {
				return nil, fmt.Errorf("decode page value: %w", err)
			}
			result = append(result, items...)
		}

		if page.NextLink == "" {
			break
		}
		next = page.NextLink
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// ParseDateFlag
// ---------------------------------------------------------------------------

// ParseDateFlag parses a flexible date string into a time.Time (local midnight).
//
// Accepted forms:
//   - "today", "yesterday", "tomorrow"
//   - "YYYY-MM-DD"
//   - "Nd" / "Nw" / "Nm" / "Ny"  (N days/weeks/months/years ago)
//   - weekday name (most recent past occurrence)
func ParseDateFlag(s string) (time.Time, error) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	lower := strings.ToLower(strings.TrimSpace(s))

	switch lower {
	case "today":
		return today, nil
	case "yesterday":
		return today.AddDate(0, 0, -1), nil
	case "tomorrow":
		return today.AddDate(0, 0, 1), nil
	}

	// YYYY-MM-DD
	if t, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return t, nil
	}

	// Nd / Nw / Nm / Ny
	if len(lower) >= 2 && strings.IndexFunc(lower[:len(lower)-1], unicode.IsDigit) >= 0 {
		unit := lower[len(lower)-1]
		numStr := lower[:len(lower)-1]
		// Verify all chars before the unit are digits.
		allDigits := true
		for _, ch := range numStr {
			if !unicode.IsDigit(ch) {
				allDigits = false
				break
			}
		}
		if allDigits && (unit == 'd' || unit == 'w' || unit == 'm' || unit == 'y') {
			var n int
			if _, err := fmt.Sscanf(numStr, "%d", &n); err == nil {
				switch unit {
				case 'd':
					return today.AddDate(0, 0, -n), nil
				case 'w':
					return today.AddDate(0, 0, -n*7), nil
				case 'm':
					return today.AddDate(0, -n, 0), nil
				case 'y':
					return today.AddDate(-n, 0, 0), nil
				}
			}
		}
	}

	// Weekday names
	weekdays := map[string]time.Weekday{
		"sunday":    time.Sunday,
		"monday":    time.Monday,
		"tuesday":   time.Tuesday,
		"wednesday": time.Wednesday,
		"thursday":  time.Thursday,
		"friday":    time.Friday,
		"saturday":  time.Saturday,
	}
	if target, ok := weekdays[lower]; ok {
		d := today
		// Walk back at most 7 days to find the most recent past occurrence.
		// If today is the target weekday we still return today.
		for i := 0; i < 7; i++ {
			if d.Weekday() == target {
				return d, nil
			}
			d = d.AddDate(0, 0, -1)
		}
	}

	return time.Time{}, fmt.Errorf("invalid date %q: use YYYY-MM-DD, Nd/Nw/Nm/Ny, today, yesterday, tomorrow, or a weekday name", s)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// shortURL truncates a URL path to at most max runes for error messages.
func shortURL(path string, max int) string {
	r := []rune(path)
	if len(r) <= max {
		return path
	}
	return string(r[:max]) + "…"
}
