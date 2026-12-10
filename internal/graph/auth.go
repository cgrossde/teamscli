package graph

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/chrome"
	"github.com/cgrossde/teamscli/internal/keychain"
)

const (
	defaultClientID = "14d82eec-204b-4c2f-b7e8-296a70dab67e" // Microsoft Graph PowerShell — PKCE public client
	defaultTenantID = "common"
	defaultScopes   = "Mail.Read Mail.ReadWrite Chat.ReadWrite Calendars.Read User.Read User.ReadBasic.All ChatMessage.Send ChannelMessage.Send Team.ReadBasic.All Channel.ReadBasic.All offline_access"
	graphBase       = "https://graph.microsoft.com/v1.0"
)

// OAuthConfig holds the PKCE client configuration. Login takes it from
// OAuthConfigFromEnv; Refresh takes it from OAuthConfigFromEntry.
type OAuthConfig struct {
	ClientID     string
	TenantID     string
	Scopes       string
	TokenURL     string
	AuthorizeURL string
}

// OAuthConfigFromEnv overrides base with the environment variables that are
// set; unset variables keep base's value. Pass OAuthConfigFromEntry of the
// existing profile so a re-login without the variables keeps the profile's
// client, tenant, and scopes. Recognised variables:
//
//	TEAMSCLI_CLIENT_ID  — OAuth application (client) ID
//	TEAMSCLI_TENANT_ID  — Azure AD tenant ID or "common"
//	TEAMSCLI_SCOPES     — space-separated OAuth scope list
func OAuthConfigFromEnv(base OAuthConfig) OAuthConfig {
	clientID := base.ClientID
	if v := os.Getenv("TEAMSCLI_CLIENT_ID"); v != "" {
		clientID = v
	}
	tenantID := base.TenantID
	if v := os.Getenv("TEAMSCLI_TENANT_ID"); v != "" {
		tenantID = v
	}
	scopes := base.Scopes
	if v := os.Getenv("TEAMSCLI_SCOPES"); v != "" {
		scopes = v
	}
	return newOAuthConfig(clientID, tenantID, scopes)
}

// newOAuthConfig builds an OAuthConfig for a client/tenant/scope set.
func newOAuthConfig(clientID, tenantID, scopes string) OAuthConfig {
	base := "https://login.microsoftonline.com/" + tenantID + "/oauth2/v2.0/"
	return OAuthConfig{
		ClientID:     clientID,
		TenantID:     tenantID,
		Scopes:       scopes,
		TokenURL:     base + "token",
		AuthorizeURL: base + "authorize",
	}
}

// OAuthConfigFromEntry returns the OAuth configuration stored with a profile.
// Empty fields fall back to the compiled-in defaults, so an entry written by
// upstream teamscli (no stored config) refreshes with the defaults, and a
// future change to the default scopes reaches those profiles automatically.
func OAuthConfigFromEntry(e keychain.Entry) OAuthConfig {
	clientID := e.ClientID
	if clientID == "" {
		clientID = defaultClientID
	}
	tenantID := e.TenantID
	if tenantID == "" {
		tenantID = defaultTenantID
	}
	scopes := e.Scopes
	if scopes == "" {
		scopes = defaultScopes
	}
	return newOAuthConfig(clientID, tenantID, scopes)
}

// Login performs the PKCE authorization-code flow and returns a populated
// keychain.Entry. The browser is opened via Chrome with corporate SSO certificate
// auto-selection so the flow completes without admin-consent prompts.
//
// whileChromeOpen, when non-nil, is called after the Graph auth code is received
// but before Chrome is closed. It is intended for the Plane A CDP flow, which
// attaches to the same Chrome instance. Its error is returned as callbackErr;
// a non-nil callbackErr does not abort the login itself.
func Login(ctx context.Context, cfg OAuthConfig, profile string, whileChromeOpen func(ctx context.Context) error) (entry keychain.Entry, loginErr error, callbackErr error) {
	verifier, challenge, err := GenerateVerifier()
	if err != nil {
		return keychain.Entry{}, fmt.Errorf("generate PKCE verifier: %w", err), nil
	}

	// Port 3199 is hardcoded: the app registration redirect URI is http://localhost:3199.
	ln, err := net.Listen("tcp", "127.0.0.1:3199")
	if err != nil {
		return keychain.Entry{}, fmt.Errorf("bind port 3199 for OAuth callback: %w\n(is another teamscli login already in progress?)", err), nil
	}
	redirectURI := "http://localhost:3199"

	q := url.Values{}
	q.Set("client_id", cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", cfg.Scopes)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL := cfg.AuthorizeURL + "?" + q.Encode()

	codeCh := make(chan string, 1)
	srv := &http.Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html><body><p>Authenticated! You may close this window.</p></body></html>")
		if code != "" {
			select {
			case codeCh <- code:
			default:
			}
		}
		// Shut down asynchronously so the response can be flushed first.
		go func() { _ = srv.Shutdown(context.Background()) }()
	})
	srv.Handler = mux

	go func() { _ = srv.Serve(ln) }()

	chromeProfileDir := chrome.ProfileDir()
	if err := openWithChrome(authURL, chromeProfileDir); err != nil {
		return keychain.Entry{}, fmt.Errorf("open browser: %w", err), nil
	}
	// Chrome is now running; close it when we return regardless of outcome.
	defer closeChromeWindow(chromeProfileDir)

	var code string
	select {
	case code = <-codeCh:
	case <-time.After(120 * time.Second):
		_ = srv.Shutdown(context.Background())
		return keychain.Entry{}, fmt.Errorf("timed out waiting for browser callback — try again"), nil
	}

	// Run the caller-supplied work (e.g. Plane A CDP flow) while Chrome is
	// still alive. Non-fatal: returned as callbackErr so the caller can decide
	// whether to surface it.
	if whileChromeOpen != nil {
		callbackErr = whileChromeOpen(ctx)
	}

	tokCtx, cancel := context.WithTimeout(ctx, TokenTimeout)
	defer cancel()
	tok, err := postToken(tokCtx, cfg.TokenURL, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {cfg.ClientID},
		"code_verifier": {verifier},
		"scope":         {cfg.Scopes},
	})
	if err != nil {
		return keychain.Entry{}, fmt.Errorf("token exchange: %w", err), callbackErr
	}

	upn, err := fetchMe(tok.AccessToken)
	if err != nil {
		return keychain.Entry{}, fmt.Errorf("fetch user principal name: %w", err), callbackErr
	}

	// Persist only values that differ from the compiled-in defaults. Default
	// profiles stay empty, so a later release can change defaultScopes and
	// every default profile picks it up without a new login.
	entry = keychain.Entry{
		Profile:      profile,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
		Account:      upn,
	}
	if cfg.ClientID != defaultClientID {
		entry.ClientID = cfg.ClientID
	}
	if cfg.TenantID != defaultTenantID {
		entry.TenantID = cfg.TenantID
	}
	if cfg.Scopes != defaultScopes {
		entry.Scopes = cfg.Scopes
	}
	return entry, nil, callbackErr
}

// Refresh exchanges e's Graph refresh token for a new access token and returns
// e with the Graph fields updated; every other field is preserved. A rejected
// grant yields a corrective error directing the user to log in again.
func Refresh(cfg OAuthConfig, e keychain.Entry) (keychain.Entry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), TokenTimeout)
	defer cancel()
	tok, err := postToken(ctx, cfg.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {e.RefreshToken},
		"client_id":     {cfg.ClientID},
		"scope":         {cfg.Scopes},
	})
	if err != nil {
		var te *TokenError
		if errors.As(err, &te) && te.Code == "invalid_grant" {
			return keychain.Entry{}, fmt.Errorf("Graph refresh token rejected (%w) — run: teamscli auth login --profile %s", err, e.Profile)
		}
		return keychain.Entry{}, fmt.Errorf("refresh Graph token: %w", err)
	}

	e.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		e.RefreshToken = tok.RefreshToken
	}
	e.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	e.SavedAt = time.Time{} // Save stamps it
	return e, nil
}

// GetValidToken returns a non-expired access token for profile, refreshing
// automatically when needed. It saves the updated entry back to the keychain.
// The profile's stored OAuth configuration decides everything; environment
// variables only affect Login.
func GetValidToken(profile string) (string, error) {
	e, err := loadEntry(profile)
	if err != nil {
		return "", err
	}

	cfg := OAuthConfigFromEntry(e)

	if graphTokenValid(e) {
		return e.AccessToken, nil
	}

	var token string
	err = keychain.WithLock(profile, func() error {
		// Reload: another process may have refreshed while we waited.
		e, err := loadEntry(profile)
		if err != nil {
			return err
		}
		if graphTokenValid(e) {
			token = e.AccessToken
			return nil
		}
		refreshed, err := Refresh(cfg, e)
		if err != nil {
			return err
		}
		// Non-fatal: caller still gets a valid token.
		_ = keychain.Save(refreshed)
		token = refreshed.AccessToken
		return nil
	})
	return token, err
}

// AccessTokenScopes decodes the scopes granted to a delegated Graph access
// token. The token signature is not verified: the token came from our own
// token endpoint, and this is only used to choose an execution path.
//
// Delegated v2 tokens carry a space-separated "scp" claim. A few token shapes
// use "scopes" instead; both are handled. An absent claim yields an empty set.
func AccessTokenScopes(token string) (map[string]struct{}, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("access token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		payload, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("decode access token payload: %w", err)
		}
	}

	var claims struct {
		Scp    string `json:"scp"`
		Scopes string `json:"scopes"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("decode access token claims: %w", err)
	}

	raw := claims.Scp
	if raw == "" {
		raw = claims.Scopes
	}
	granted := make(map[string]struct{})
	for _, scope := range strings.Fields(raw) {
		granted[strings.ToLower(scope)] = struct{}{}
	}
	return granted, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func loadEntry(profile string) (keychain.Entry, error) {
	e, err := keychain.Load(profile)
	if err != nil {
		if errors.Is(err, keychain.ErrNotFound) {
			return keychain.Entry{}, fmt.Errorf("no credentials for profile %q — run: teamscli auth login", profile)
		}
		return keychain.Entry{}, fmt.Errorf("load keychain entry: %w", err)
	}
	return e, nil
}

func graphTokenValid(e keychain.Entry) bool {
	return e.AccessToken != "" && time.Now().Add(5*time.Minute).Before(e.ExpiresAt)
}

// postToken POSTs form values to tokenURL and decodes the response.
func postToken(ctx context.Context, tokenURL string, vals url.Values) (TokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(vals.Encode()))
	if err != nil {
		return TokenResponse{}, fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("POST token endpoint: %w", err)
	}
	defer resp.Body.Close()
	return DecodeTokenResponse(resp)
}

// GenerateVerifier creates a PKCE code_verifier and its SHA-256 code_challenge.
// Exported so internal/planea can run its own PKCE flow without duplicating crypto.
func GenerateVerifier() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64url(b)
	h := sha256.Sum256([]byte(verifier))
	challenge = base64url(h[:])
	return verifier, challenge, nil
}

// base64url encodes b using Base64 URL encoding without padding.
func base64url(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// fetchMe retrieves the userPrincipalName of the authenticated user.
func fetchMe(accessToken string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, graphBase+"/me?$select=userPrincipalName", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET /me: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read /me response: %w", err)
	}

	var me struct {
		UPN string `json:"userPrincipalName"`
	}
	if err := json.Unmarshal(body, &me); err != nil {
		return "", fmt.Errorf("decode /me response: %w", err)
	}
	return me.UPN, nil
}

// openWithChrome launches a Chrome window for the PKCE auth flow and returns
// once the window is up. On macOS it uses `open -n -a <App>` to force a new
// foreground window even when Chrome is already running. On other platforms it
// runs the binary directly.
func openWithChrome(authURL, profileDir string) error {
	binary, err := chrome.FindBinary()
	if err != nil {
		return exec.Command("open", authURL).Start()
	}

	_ = os.MkdirAll(profileDir, 0o700)

	chromeArgs := []string{
		"--no-sandbox",
		"--new-window",
		// Suppress "Chrome didn't shut down correctly" / "Restore pages?" dialog.
		"--no-restore-last-session",
		"--disable-session-crashed-bubble",
		// Expose a CDP endpoint so the Plane A login can attach to this running
		// instance and navigate a tab without spawning a second Chrome process.
		"--remote-debugging-port=9223",
		"--user-data-dir=" + profileDir,
	}
	for _, s := range chrome.Switches() {
		chromeArgs = append(chromeArgs, s.Arg())
	}
	chromeArgs = append(chromeArgs, authURL)

	// On macOS: derive the .app bundle path from the binary path and use
	// `open -n -a <App> --args <flags>` — -n forces a new Chrome instance even
	// when Chrome is already running, and open(1) brings it to the foreground.
	// open(1) exits immediately once Chrome is launched, so there is no process
	// handle to track; closeChromeWindow targets Chrome by --user-data-dir.
	appBundle := chromeAppBundle(binary)
	if appBundle != "" {
		openArgs := append([]string{"-n", "-a", appBundle, "--args"}, chromeArgs...)
		return exec.Command("open", openArgs...).Start()
	}

	// Non-macOS fallback: run the binary directly.
	return exec.Command(binary, chromeArgs...).Start()
}

// chromeAppBundle returns the .app bundle path for the given Chrome binary, or
// "" if the binary is not inside a macOS .app bundle.
// "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" → "/Applications/Google Chrome.app"
func chromeAppBundle(binary string) string {
	p := binary
	for {
		dir := filepath.Dir(p)
		if dir == p {
			return ""
		}
		if filepath.Ext(dir) == ".app" {
			return dir
		}
		p = dir
	}
}

// closeChromeWindow terminates the Chrome instance launched with the given
// user-data-dir. Sends SIGTERM so Chrome can flush session state (avoids the
// "Restore pages?" dialog), then waits briefly before sending SIGKILL if it
// hasn't exited yet. Targets only the teamscli-owned profile via the unique
// user-data-dir path.
func closeChromeWindow(profileDir string) {
	// SIGTERM first — gives Chrome time to flush session state cleanly
	// and avoids the "Restore pages?" dialog on next launch.
	// "--" is required: the pattern starts with "--user-data-dir" which pkill
	// would otherwise parse as a flag, causing a silent exit-2 failure.
	_ = exec.Command("pkill", "-TERM", "-f", "--", "--user-data-dir="+profileDir).Run()
	// Wait up to 1.5s for Chrome to exit; the window should disappear in this window.
	time.Sleep(1500 * time.Millisecond)
	// SIGKILL any remaining processes (renderer helpers, GPU process, etc.).
	_ = exec.Command("pkill", "-KILL", "-f", "--", "--user-data-dir="+profileDir).Run()
}
