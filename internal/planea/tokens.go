// Package planea implements the Plane A (Teams internal) API client.
// It manages per-scope access tokens derived from a single Plane A refresh
// token, a SkypeToken, and the me-snapshot cache needed for region routing.
package planea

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

// ErrPlaneANotAvailable is returned when the profile has no Plane A refresh token.
// Callers can use errors.Is to detect this and fall back gracefully.
var ErrPlaneANotAvailable = errors.New("Plane A not available")

// Plane A OAuth2 constants.  client_id 5e3ce6c0 is the Teams web application —
// a Microsoft first-party public client, pre-consented in most tenants.
// refresh_token bound to 14d82eec (Graph PowerShell) cannot be used here;
// a separate PKCE flow is required.
const (
	PlaneAClientID    = "5e3ce6c0-2b1f-4285-8d4b-75ee78787346"
	planeATokenURL    = "https://login.microsoftonline.com/common/oauth2/v2.0/token"
	planeARedirectURI = "https://teams.cloud.microsoft/v2"

	// Scopes — one per API family.
	ScopeIC3         = "https://ic3.teams.office.com/.default openid profile offline_access"
	ScopeChatSvcAgg  = "https://chatsvcagg.teams.microsoft.com/.default openid profile offline_access"
	ScopeSpaces      = "https://api.spaces.skype.com/.default openid profile offline_access"
	ScopePresence    = "https://presence.teams.microsoft.com/.default openid profile offline_access"
	ScopeSubstrate   = "https://substrate.office.com/.default openid profile offline_access"

	// tokenExpiryMargin is how early we treat a token as expired to avoid
	// race conditions at the boundary.
	tokenExpiryMargin = 5 * time.Minute
)

// AllPlaneAScopes is the ordered list of scopes acquired during auth login.
var AllPlaneAScopes = []string{ScopeIC3, ScopeChatSvcAgg, ScopeSpaces, ScopePresence, ScopeSubstrate}

// tokenResponse is the JSON payload from the OAuth2 token endpoint.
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

func (c cachedToken) valid() bool {
	return c.value != "" && time.Now().Add(tokenExpiryMargin).Before(c.expiresAt)
}

// TokenManager manages Plane A access tokens keyed by scope string.
// Only the refresh token is persisted (in the keychain); access tokens are
// cached in memory for the process lifetime.
type TokenManager struct {
	profile string
	mu      sync.Mutex
	cache   map[string]cachedToken // keyed by scope string
}

// NewTokenManager creates a TokenManager for the given profile.
// The PlaneARefreshToken is loaded from the keychain on the first GetToken call.
func NewTokenManager(profile string) *TokenManager {
	return &TokenManager{
		profile: profile,
		cache:   make(map[string]cachedToken),
	}
}

// GetToken returns a valid access token for the given scope, refreshing if
// necessary.  The updated refresh token is persisted to the keychain when it
// changes.
func (m *TokenManager) GetToken(ctx context.Context, scope string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if t, ok := m.cache[scope]; ok && t.valid() {
		return t.value, nil
	}

	e, err := keychain.Load(m.profile)
	if err != nil {
		return "", fmt.Errorf("load keychain entry for profile %q: %w", m.profile, err)
	}

	if e.PlaneARefreshToken == "" {
		return "", fmt.Errorf("%w for profile %q — run: teamscli auth reauth --profile %s", ErrPlaneANotAvailable, m.profile, m.profile)
	}

	tok, err := postPlaneAToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {e.PlaneARefreshToken},
		"client_id":     {PlaneAClientID},
		"scope":         {scope},
		"redirect_uri":  {planeARedirectURI},
	})
	if err != nil {
		return "", wrapPlaneATokenErr(err, m.profile)
	}

	m.cache[scope] = cachedToken{
		value:     tok.AccessToken,
		expiresAt: time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}

	// Persist any new refresh token the server issued.
	if tok.RefreshToken != "" && tok.RefreshToken != e.PlaneARefreshToken {
		e.PlaneARefreshToken = tok.RefreshToken
		_ = keychain.Save(e) // best-effort; caller still gets a valid token
	}

	return tok.AccessToken, nil
}


// postPlaneAToken is a thin wrapper around the token endpoint.
func postPlaneAToken(ctx context.Context, vals url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, planeATokenURL,
		strings.NewReader(vals.Encode()))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// AADSTS9002327: SPA client-type tokens require a cross-origin request.
	// The Origin header must match the registered redirect URI's origin.
	req.Header.Set("Origin", "https://teams.cloud.microsoft")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("POST Plane A token endpoint: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("read token response: %w", err)
	}

	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return tokenResponse{}, fmt.Errorf("decode token response: %w", err)
	}
	if tok.Error != "" {
		return tokenResponse{}, fmt.Errorf("%s: %s", tok.Error, tok.ErrorDesc)
	}
	return tok, nil
}

// wrapPlaneATokenErr annotates known AAD conditional-access error codes.
func wrapPlaneATokenErr(err error, profile string) error {
	msg := err.Error()
	for _, code := range []string{"AADSTS50158", "AADSTS50076", "AADSTS53003"} {
		if strings.Contains(msg, code) {
			return fmt.Errorf("Plane A conditional access blocked (%s) — run: teamscli auth reauth --profile %s", code, profile)
		}
	}
	return fmt.Errorf("Plane A token refresh failed: %w — run: teamscli auth reauth --profile %s", err, profile)
}
