package planea

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client is the Plane A HTTP client.  It selects the correct token and headers
// per destination host, mirroring the routing table in purple-teams:
// teams_connection.c.
//
// All Plane A hosts require at minimum:
//   - Authorization: Bearer <scope-appropriate token>
//   - Referer / Origin: https://teams.cloud.microsoft/
//   - User-Agent: Teams PWA UA string
//
// Chatsvc endpoints (under /api/chatsvc/) additionally require:
//   - X-Skypetoken
//   - X-Stratus-Caller / X-Stratus-Request
//   - Accept: application/json; ver=1.0
//
// CSA channel endpoints (under /api/csa/) use the chatsvcagg Bearer and
// X-Skypetoken.
type Client struct {
	tm  *TokenManager
	stm *SkypeTokenManager
	hc  *http.Client
}

// NewClient creates a Plane A client for the given profile.
func NewClient(profile string) *Client {
	tm := NewTokenManager(profile)
	return &Client{
		tm:  tm,
		stm: NewSkypeTokenManager(tm),
		hc:  &http.Client{Timeout: 30 * time.Second},
	}
}

// host classifiers
func isChatsvc(path string) bool  { return len(path) > 11 && path[:12] == "/api/chatsvc" }
func isCSA(path string) bool      { return len(path) > 7 && path[:8] == "/api/csa" }
func isMT(path string) bool       { return len(path) > 6 && path[:7] == "/api/mt" }
func isPresence(path string) bool { return len(path) >= 3 && path[:3] == "/v1" }
func isSubstrate(path string) bool {
	return (len(path) > 14 && path[:15] == "/searchservice/") || (len(path) > 7 && path[:8] == "/search/")
}

const (
	teamsCloudBase = "https://teams.cloud.microsoft"
	presenceBase   = "https://presence.teams.microsoft.com"
	substrateBase  = "https://substrate.office.com"

	teamsUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Teams/24.8.0.0 Chrome/120.0.6099.199 Safari/537.36"
)

// doRaw executes a Plane A request and returns the raw response bytes.
// It applies the same auth and headers regardless of caller (Do, GetRaw, etc.).
func (c *Client) doRaw(ctx context.Context, method, path string, reqBody any) ([]byte, error) {
	var scope, base string
	switch {
	case isChatsvc(path):
		scope = ScopeIC3
		base = teamsCloudBase
	case isCSA(path):
		scope = ScopeChatSvcAgg
		base = teamsCloudBase
	case isMT(path):
		scope = ScopeSpaces
		base = teamsCloudBase
	case isPresence(path):
		scope = ScopePresence
		base = presenceBase
	case isSubstrate(path):
		scope = ScopeSubstrate
		base = substrateBase
	default:
		scope = ScopeSpaces
		base = teamsCloudBase
	}

	bearer, err := c.tm.GetToken(ctx, scope)
	if err != nil {
		return nil, err
	}

	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, base+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build Plane A request %s %s: %w", method, path, err)
	}

	// Universal headers.
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Referer", "https://teams.cloud.microsoft/")
	req.Header.Set("Origin", "https://teams.cloud.microsoft")
	req.Header.Set("User-Agent", teamsUA)
	if isSubstrate(path) {
		req.Header.Set("Origin", "https://teams.microsoft.com")
		req.Header.Set("Referer", "https://teams.microsoft.com/")
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// Chatsvc and CSA additionally require the skypetoken.
	if isChatsvc(path) || isCSA(path) {
		st, err := c.stm.GetSkypeToken(ctx)
		if err != nil {
			return nil, fmt.Errorf("get skypetoken: %w", err)
		}
		req.Header.Set("X-Skypetoken", st)
		if isChatsvc(path) {
			req.Header.Set("X-Stratus-Caller", "skypeteams")
			req.Header.Set("X-Stratus-Request", newStratusRequestID())
			req.Header.Set("Accept", "application/json; ver=1.0")
		}
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Plane A %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read Plane A response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, &HTTPError{StatusCode: resp.StatusCode, Body: snippet}
	}

	return raw, nil
}

// Do executes a Plane A request against the given absolute path (e.g.
// "/api/chatsvc/<region>/v1/…") and JSON-decodes the response into out.
// Pass out=nil to discard the response body.
func (c *Client) Do(ctx context.Context, method, path string, reqBody any, out any) error {
	raw, err := c.doRaw(ctx, method, path, reqBody)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode Plane A response: %w", err)
		}
	}
	return nil
}

// GetRaw issues a GET and returns the raw response bytes (no JSON decode).
// Used by callers that need to decode the envelope themselves (e.g. paginated feeds).
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, error) {
	return c.doRaw(ctx, http.MethodGet, path, nil)
}

// Get issues a GET request and JSON-decodes the response into out.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.Do(ctx, http.MethodGet, path, nil, out)
}

// Post marshals reqBody as JSON, issues a POST, and decodes the response into out.
func (c *Client) Post(ctx context.Context, path string, reqBody any, out any) error {
	return c.Do(ctx, http.MethodPost, path, reqBody, out)
}

// HTTPError is returned when the server responds with a non-2xx status.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("Plane A HTTP %d: %s", e.StatusCode, e.Body)
}

// newStratusRequestID generates a short random hex string for X-Stratus-Request.
// The value only needs to be unique per request; full UUID overhead is unnecessary.
func newStratusRequestID() string {
	// Use the low bits of current time in nanoseconds — cheap and collision-unlikely
	// across requests within a single process.
	return fmt.Sprintf("%016x", time.Now().UnixNano())
}
