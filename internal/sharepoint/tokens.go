// Package sharepoint acquires SharePoint-scoped access tokens via the Graph
// PowerShell refresh-token grant. These tokens are distinct from Graph API
// tokens; they target a specific SharePoint tenant host.
package sharepoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cgrossde/teamscli/internal/keychain"
)

const (
	tokenExpiryMargin       = 5 * time.Minute
	graphPowerShellClientID = "14d82eec-204b-4c2f-b7e8-296a70dab67e"
	spTokenURL              = "https://login.microsoftonline.com/common/oauth2/v2.0/token"
)

// ErrInvalidGrant is returned when the SharePoint token exchange fails due to
// an invalid or expired refresh token.
var ErrInvalidGrant = errors.New("SharePoint token exchange failed; reauth required")

// tokenResponse is the JSON payload from the token endpoint.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error,omitempty"`
	ErrorDesc    string `json:"error_description,omitempty"`
}

type cachedToken struct {
	value     string
	expiresAt time.Time
}

// TokenManager acquires and caches SharePoint access tokens per tenant host.
type TokenManager struct {
	profile string
	mu      sync.Mutex
	cache   map[string]cachedToken // tenantHost -> token
}

// NewTokenManager creates a TokenManager for the given profile.
func NewTokenManager(profile string) *TokenManager {
	return &TokenManager{
		profile: profile,
		cache:   make(map[string]cachedToken),
	}
}

// GetToken returns a valid SharePoint access token for tenantHost,
// refreshing from the token endpoint when stale.
func (m *TokenManager) GetToken(ctx context.Context, tenantHost string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if t, ok := m.cache[tenantHost]; ok {
		if t.value != "" && time.Now().Add(tokenExpiryMargin).Before(t.expiresAt) {
			return t.value, nil
		}
	}

	e, err := keychain.Load(m.profile)
	if err != nil {
		return "", fmt.Errorf("sharepoint: load keychain for profile %q: %w", m.profile, err)
	}

	scope := "https://" + tenantHost + "/.default offline_access"

	tok, err := postSharePointToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {e.RefreshToken},
		"client_id":     {graphPowerShellClientID},
		"scope":         {scope},
	})
	if err != nil {
		return "", err
	}

	expiry := time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second - tokenExpiryMargin)
	m.cache[tenantHost] = cachedToken{value: tok.AccessToken, expiresAt: expiry}

	// Persist any rotated refresh token (best-effort).
	if tok.RefreshToken != "" && tok.RefreshToken != e.RefreshToken {
		e.RefreshToken = tok.RefreshToken
		_ = keychain.Save(e)
	}

	return tok.AccessToken, nil
}

// TenantHostFromURL extracts and validates the SharePoint tenant hostname from a URL.
// Returns "" when the URL is not a valid https://*.sharepoint.com URL.
func TenantHostFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	host := strings.ToLower(u.Host)
	if !strings.HasSuffix(host, ".sharepoint.com") {
		return ""
	}
	return host
}

// postSharePointToken calls the token endpoint with the given form values.
func postSharePointToken(ctx context.Context, vals url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spTokenURL,
		strings.NewReader(vals.Encode()))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("build SharePoint token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("POST SharePoint token endpoint: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("read SharePoint token response: %w", err)
	}

	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return tokenResponse{}, fmt.Errorf("decode SharePoint token response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if strings.Contains(tok.Error, "invalid_grant") || strings.Contains(string(body), "invalid_grant") {
			return tokenResponse{}, fmt.Errorf("%w: profile=%q (run: teamscli auth reauth --profile %s)",
				ErrInvalidGrant, "", "")
		}
		snippet := string(body)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return tokenResponse{}, fmt.Errorf("SharePoint token endpoint: HTTP %d: %s", resp.StatusCode, snippet)
	}

	if tok.Error != "" {
		if strings.Contains(tok.Error, "invalid_grant") {
			return tokenResponse{}, fmt.Errorf("%w: (run: teamscli auth reauth)", ErrInvalidGrant)
		}
		return tokenResponse{}, fmt.Errorf("SharePoint token: %s: %s", tok.Error, tok.ErrorDesc)
	}

	return tok, nil
}
