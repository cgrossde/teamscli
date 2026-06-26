package planea

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const skypeTokenURL = "https://teams.microsoft.com/api/authsvc/v1.0/authz"

// SkypeTokenManager acquires and caches a skypetoken for Plane A endpoints that
// require X-Skypetoken (chatsvc, asm image downloads, legacy message bus).
//
// The token is obtained by POSTing the spaces Bearer token to the authsvc
// endpoint — the same pattern used by nakasyou/teams-api.  It is cached
// in memory with a ±5-min margin on the server-reported expiresIn.
type SkypeTokenManager struct {
	tm  *TokenManager
	mu  sync.Mutex
	tok string
	exp time.Time
}

// NewSkypeTokenManager creates a SkypeTokenManager backed by the given TokenManager.
func NewSkypeTokenManager(tm *TokenManager) *SkypeTokenManager {
	return &SkypeTokenManager{tm: tm}
}

// GetSkypeToken returns a valid skypetoken, refreshing from authsvc when stale.
func (s *SkypeTokenManager) GetSkypeToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.tok != "" && time.Now().Add(tokenExpiryMargin).Before(s.exp) {
		return s.tok, nil
	}

	bearer, err := s.tm.GetToken(ctx, ScopeSpaces)
	if err != nil {
		return "", fmt.Errorf("get spaces token for skypetoken: %w", err)
	}

	tok, expiresIn, err := fetchSkypeToken(ctx, bearer)
	if err != nil {
		return "", err
	}

	s.tok = tok
	s.exp = time.Now().Add(time.Duration(expiresIn) * time.Second)
	return s.tok, nil
}

// skypeAuthResponse is the JSON shape returned by the authsvc endpoint.
// The full response is larger; we only care about the inner token fields.
type skypeAuthResponse struct {
	Tokens struct {
		SkypeToken string `json:"skypeToken"`
		ExpiresIn  int    `json:"expiresIn"`
	} `json:"tokens"`
}

func fetchSkypeToken(ctx context.Context, spacesBearer string) (token string, expiresIn int, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, skypeTokenURL, nil)
	if err != nil {
		return "", 0, fmt.Errorf("build skypetoken request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+spacesBearer)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("POST authsvc: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, fmt.Errorf("read authsvc response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return "", 0, fmt.Errorf("authsvc returned HTTP %d: %s", resp.StatusCode, snippet)
	}

	var ar skypeAuthResponse
	if err := json.Unmarshal(body, &ar); err != nil {
		return "", 0, fmt.Errorf("decode authsvc response: %w", err)
	}
	if ar.Tokens.SkypeToken == "" {
		return "", 0, fmt.Errorf("authsvc returned empty skypeToken — check spaces Bearer token")
	}
	return ar.Tokens.SkypeToken, ar.Tokens.ExpiresIn, nil
}
