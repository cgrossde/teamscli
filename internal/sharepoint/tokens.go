// Package sharepoint acquires SharePoint-scoped access tokens via the Graph
// PowerShell refresh-token grant. These tokens are distinct from Graph API
// tokens; they target a specific SharePoint tenant host.
package sharepoint

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
)

const (
	tokenExpiryMargin       = 5 * time.Minute
	graphPowerShellClientID = "14d82eec-204b-4c2f-b7e8-296a70dab67e"
)

// spTokenURL is a var so tests can point it at an httptest server.
var spTokenURL = "https://login.microsoftonline.com/common/oauth2/v2.0/token"

// ErrInvalidGrant is returned when the SharePoint token exchange fails due to
// an invalid or expired refresh token.
var ErrInvalidGrant = errors.New("SharePoint token exchange failed; reauth required")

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

	scope := "https://" + tenantHost + "/.default offline_access"

	var tok graph.TokenResponse
	err := keychain.WithLock(m.profile, func() error {
		e, err := keychain.Load(m.profile)
		if err != nil {
			return fmt.Errorf("sharepoint: load keychain for profile %q: %w", m.profile, err)
		}
		tok, err = postSharePointToken(ctx, m.profile, url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {e.RefreshToken},
			"client_id":     {graphPowerShellClientID},
			"scope":         {scope},
		})
		if err != nil {
			return err
		}
		// Persist any rotated refresh token (best-effort).
		if tok.RefreshToken != "" && tok.RefreshToken != e.RefreshToken {
			e.RefreshToken = tok.RefreshToken
			_ = keychain.Save(e)
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	expiry := time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second - tokenExpiryMargin)
	m.cache[tenantHost] = cachedToken{value: tok.AccessToken, expiresAt: expiry}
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
func postSharePointToken(ctx context.Context, profile string, vals url.Values) (graph.TokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, graph.TokenTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spTokenURL,
		strings.NewReader(vals.Encode()))
	if err != nil {
		return graph.TokenResponse{}, fmt.Errorf("build SharePoint token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return graph.TokenResponse{}, fmt.Errorf("POST SharePoint token endpoint: %w", err)
	}
	defer resp.Body.Close()

	tok, err := graph.DecodeTokenResponse(resp)
	if err != nil {
		var te *graph.TokenError
		if errors.As(err, &te) && te.Code == "invalid_grant" {
			return graph.TokenResponse{}, fmt.Errorf("%w: profile=%q (run: teamscli auth reauth --profile %s)",
				ErrInvalidGrant, profile, profile)
		}
		return graph.TokenResponse{}, fmt.Errorf("SharePoint token: %w", err)
	}
	return tok, nil
}
