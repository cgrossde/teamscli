// Package planea implements the Plane A (Teams internal) API client.
// It manages per-scope access tokens derived from a single Plane A refresh
// token, a SkypeToken, and the me-snapshot cache needed for region routing.
package planea

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
)

// ErrPlaneANotAvailable is returned when the profile has no usable Plane A
// session and only an interactive `auth reauth` can restore it.
// Callers can use errors.Is to detect this and fall back gracefully.
var ErrPlaneANotAvailable = errors.New("Plane A not available")

// Progress receives one-line notices about slow background work (a headless
// Chrome renewal blocks a command for 2–45 s). nil = silent. main sets it to
// stderr.
var Progress io.Writer

// Plane A OAuth2 constants.  client_id 5e3ce6c0 is the Teams web application —
// a Microsoft first-party public client, pre-consented in most tenants.
// refresh_token bound to 14d82eec (Graph PowerShell) cannot be used here;
// a separate PKCE flow is required.
const (
	PlaneAClientID    = "5e3ce6c0-2b1f-4285-8d4b-75ee78787346"
	planeARedirectURI = "https://teams.cloud.microsoft/v2"

	// Scopes — one per API family.
	ScopeIC3        = "https://ic3.teams.office.com/.default openid profile offline_access"
	ScopeChatSvcAgg = "https://chatsvcagg.teams.microsoft.com/.default openid profile offline_access"
	ScopeSpaces     = "https://api.spaces.skype.com/.default openid profile offline_access"
	ScopePresence   = "https://presence.teams.microsoft.com/.default openid profile offline_access"
	ScopeSubstrate  = "https://substrate.office.com/.default openid profile offline_access"

	// tokenExpiryMargin is how early we treat a token as expired to avoid
	// race conditions at the boundary.
	tokenExpiryMargin = 5 * time.Minute
)

// planeATokenURL is a var so tests can point it at an httptest server.
var planeATokenURL = "https://login.microsoftonline.com/common/oauth2/v2.0/token"

// AllPlaneAScopes is the ordered list of scopes acquired during auth login.
var AllPlaneAScopes = []string{ScopeIC3, ScopeChatSvcAgg, ScopeSpaces, ScopePresence, ScopeSubstrate}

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
	// renewErr is the first failed headless renewal in this process. Later
	// scopes return it instead of launching Chrome again.
	renewErr error
}

// NewTokenManager creates a TokenManager for the given profile.
// The PlaneARefreshToken is loaded from the keychain on the first GetToken call.
func NewTokenManager(profile string) *TokenManager {
	return &TokenManager{
		profile: profile,
		cache:   make(map[string]cachedToken),
	}
}

// errNoRefreshToken marks an entry without a Plane A refresh token.
var errNoRefreshToken = errors.New("no Plane A refresh token")

// GetToken returns a valid access token for the given scope, refreshing if
// necessary. When the stored refresh token has expired or been revoked, it
// renews the Plane A session in headless Chrome and retries once. The updated
// refresh token is persisted to the keychain when it changes.
func (m *TokenManager) GetToken(ctx context.Context, scope string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if t, ok := m.cache[scope]; ok && t.valid() {
		return t.value, nil
	}

	tok, usedRT, err := m.refresh(ctx, scope)
	if err != nil {
		tok, err = m.recover(ctx, scope, usedRT, err)
		if err != nil {
			return "", err
		}
	}

	m.cache[scope] = cachedToken{
		value:     tok.AccessToken,
		expiresAt: time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}
	return tok.AccessToken, nil
}

// refresh redeems the stored refresh token for scope under the keychain lock
// and persists a rotated refresh token. It returns the refresh token it used
// so a later renewal can tell whether another process replaced it.
func (m *TokenManager) refresh(ctx context.Context, scope string) (tok graph.TokenResponse, usedRT string, err error) {
	err = keychain.WithLock(m.profile, func() error {
		e, err := keychain.Load(m.profile)
		if err != nil {
			return fmt.Errorf("load keychain entry for profile %q: %w", m.profile, err)
		}
		if e.PlaneARefreshToken == "" {
			return errNoRefreshToken
		}
		usedRT = e.PlaneARefreshToken
		tok, err = redeemRefreshToken(ctx, usedRT, scope)
		if err != nil {
			return err
		}
		// PlaneAAcquiredAt stays: AAD counts the 24 h limit from the
		// authorization-code exchange, not from rotation.
		if tok.RefreshToken != "" && tok.RefreshToken != usedRT {
			e.PlaneARefreshToken = tok.RefreshToken
			_ = keychain.Save(e) // best-effort; caller still gets a valid token
		}
		return nil
	})
	return tok, usedRT, err
}

// recover handles a failed refresh: renewable failures get one headless
// reacquire followed by a retry; everything else becomes the caller's error.
func (m *TokenManager) recover(ctx context.Context, scope, usedRT string, refreshErr error) (graph.TokenResponse, error) {
	if errors.Is(refreshErr, errNoRefreshToken) {
		// No foreground reacquire: without a refresh attempt there is no
		// network signal, so an offline laptop would stall every command on
		// Chrome. The daemon and `auth refresh` heal empty entries instead.
		return graph.TokenResponse{}, fmt.Errorf("%w: no Plane A token for profile %q — run: teamscli auth reauth --profile %s (opens a browser)",
			ErrPlaneANotAvailable, m.profile, m.profile)
	}

	switch classifyTokenErr(refreshErr) {
	case actionTransient:
		return graph.TokenResponse{}, fmt.Errorf("Plane A token refresh failed: %w — retry; if it persists run: teamscli auth reauth --profile %s", refreshErr, m.profile)
	case actionBlocked:
		return graph.TokenResponse{}, blockedErr(m.profile, refreshErr)
	case actionFail:
		return graph.TokenResponse{}, fmt.Errorf("Plane A token refresh failed: %w — run: teamscli auth reauth --profile %s", refreshErr, m.profile)
	}

	if m.renewErr != nil {
		return graph.TokenResponse{}, m.renewErr
	}
	if NeedsInteractive(m.profile) {
		return graph.TokenResponse{}, interactiveErr(m.profile, refreshErr)
	}
	if _, err := renewSession(ctx, m.profile, func(e keychain.Entry) bool {
		return e.PlaneARefreshToken == "" || e.PlaneARefreshToken == usedRT
	}); err != nil {
		m.renewErr = err
		return graph.TokenResponse{}, err
	}

	tok, _, err := m.refresh(ctx, scope)
	if err != nil {
		return graph.TokenResponse{}, fmt.Errorf("Plane A token refresh failed after renewal: %w — run: teamscli auth reauth --profile %s", err, m.profile)
	}
	return tok, nil
}

func interactiveErr(profile string, cause error) error {
	return fmt.Errorf("%w: Plane A session needs an interactive login (%w) — run: teamscli auth reauth --profile %s (opens a browser)",
		ErrPlaneANotAvailable, cause, profile)
}

func blockedErr(profile string, cause error) error {
	return fmt.Errorf("%w: conditional access blocked Plane A (%w) — run: teamscli auth reauth --profile %s",
		ErrPlaneANotAvailable, cause, profile)
}

// tokenAction is what GetToken does with a failed refresh.
type tokenAction int

const (
	actionTransient tokenAction = iota // return the error; no Chrome, no flag
	actionBlocked                      // conditional access: Chrome login would be blocked too
	actionRenewable                    // reacquire the session in headless Chrome
	actionFail                         // return the error as-is
)

// classifyTokenErr maps a refresh failure to an action. Specific AADSTS codes
// win over the OAuth error field: AAD reports expiry (700084), MFA (50076) and
// conditional-access blocks (53003) all as error=invalid_grant.
func classifyTokenErr(err error) tokenAction {
	var te *graph.TokenError
	if !errors.As(err, &te) || te.Status >= 500 {
		// Transport errors, deadlines, non-JSON 2xx bodies, server errors.
		return actionTransient
	}
	if te.HasAADSTS(53000) || te.HasAADSTS(53003) {
		return actionBlocked
	}
	switch te.Code {
	case "invalid_grant", "interaction_required":
		return actionRenewable
	}
	return actionFail
}

// redeemRefreshToken exchanges a Plane A refresh token for an access token.
func redeemRefreshToken(ctx context.Context, refreshToken, scope string) (graph.TokenResponse, error) {
	return postPlaneAToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {PlaneAClientID},
		"scope":         {scope},
		"redirect_uri":  {planeARedirectURI},
	})
}

// postPlaneAToken is a thin wrapper around the token endpoint.
func postPlaneAToken(ctx context.Context, vals url.Values) (graph.TokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, graph.TokenTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, planeATokenURL,
		strings.NewReader(vals.Encode()))
	if err != nil {
		return graph.TokenResponse{}, fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// AADSTS9002327: SPA client-type tokens require a cross-origin request.
	// The Origin header must match the registered redirect URI's origin.
	req.Header.Set("Origin", "https://teams.cloud.microsoft")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return graph.TokenResponse{}, fmt.Errorf("POST Plane A token endpoint: %w", err)
	}
	defer resp.Body.Close()
	return graph.DecodeTokenResponse(resp)
}
