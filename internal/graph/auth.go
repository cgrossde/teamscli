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

	"github.com/cgrossde/teamscli/internal/keychain"
)

const (
	defaultClientID = "14d82eec-204b-4c2f-b7e8-296a70dab67e" // Microsoft Graph PowerShell — PKCE public client
	defaultTenantID = "common"
	defaultScopes   = "Mail.Read Mail.ReadWrite Chat.ReadWrite Calendars.Read User.Read User.ReadBasic.All ChatMessage.Send ChannelMessage.Send Team.ReadBasic.All Channel.ReadBasic.All offline_access"
	graphBase       = "https://graph.microsoft.com/v1.0"
)

// OAuthConfig holds the PKCE client configuration. Callers resolve it once via
// OAuthConfigFromEnv and pass it to Login and Refresh.
type OAuthConfig struct {
	ClientID     string
	TenantID     string
	Scopes       string
	TokenURL     string
	AuthorizeURL string
}

// OAuthConfigFromEnv builds an OAuthConfig from environment variables, falling
// back to compiled-in defaults. Recognised variables:
//
//	TEAMSCLI_CLIENT_ID  — OAuth application (client) ID
//	TEAMSCLI_TENANT_ID  — Azure AD tenant ID or "common"
//	TEAMSCLI_SCOPES     — space-separated OAuth scope list
func OAuthConfigFromEnv() OAuthConfig {
	clientID := defaultClientID
	if v := os.Getenv("TEAMSCLI_CLIENT_ID"); v != "" {
		clientID = v
	}
	tenantID := defaultTenantID
	if v := os.Getenv("TEAMSCLI_TENANT_ID"); v != "" {
		tenantID = v
	}
	scopes := defaultScopes
	if v := os.Getenv("TEAMSCLI_SCOPES"); v != "" {
		scopes = v
	}
	base := "https://login.microsoftonline.com/" + tenantID + "/oauth2/v2.0/"
	return OAuthConfig{
		ClientID:     clientID,
		TenantID:     tenantID,
		Scopes:       scopes,
		TokenURL:     base + "token",
		AuthorizeURL: base + "authorize",
	}
}

// TokenResponse is the JSON payload returned by the Microsoft token endpoint.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	Error        string `json:"error,omitempty"`
	ErrorDesc    string `json:"error_description,omitempty"`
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

	chromeProfileDir := filepath.Join(os.Getenv("HOME"), ".config", "teamscli", "chrome-profile")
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

	tok, err := postToken(cfg.TokenURL, url.Values{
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

	return keychain.Entry{
		Profile:      profile,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
		Account:      upn,
	}, nil, callbackErr
}

// Refresh exchanges a refresh token for a new access token. On 4xx it returns
// a corrective error directing the user to re-authenticate.
func Refresh(cfg OAuthConfig, e keychain.Entry) (keychain.Entry, error) {
	tok, err := postToken(cfg.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {e.RefreshToken},
		"client_id":     {cfg.ClientID},
		"scope":         {cfg.Scopes},
	})
	if err != nil {
		return keychain.Entry{}, fmt.Errorf("refresh token expired — run: teamscli auth login --profile %s", e.Profile)
	}

	return keychain.Entry{
		Profile:      e.Profile,
		Account:      e.Account,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}, nil
}

// GetValidToken returns a non-expired access token for profile, refreshing
// automatically when needed. It saves the updated entry back to the keychain.
func GetValidToken(cfg OAuthConfig, profile string) (string, error) {
	e, err := keychain.Load(profile)
	if err != nil {
		if errors.Is(err, keychain.ErrNotFound) {
			return "", fmt.Errorf("no credentials for profile %q — run: teamscli auth login", profile)
		}
		return "", fmt.Errorf("load keychain entry: %w", err)
	}

	if e.AccessToken != "" && time.Now().Add(5*time.Minute).Before(e.ExpiresAt) {
		return e.AccessToken, nil
	}

	refreshed, err := Refresh(cfg, e)
	if err != nil {
		return "", err
	}

	if saveErr := keychain.Save(refreshed); saveErr != nil {
		// Non-fatal: caller still gets a valid token.
		_ = saveErr
	}

	return refreshed.AccessToken, nil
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

// postToken POSTs form values to the given token endpoint and decodes the response.
func postToken(tokenURL string, vals url.Values) (TokenResponse, error) {
	resp, err := http.PostForm(tokenURL, vals)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("POST token endpoint: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("read token response: %w", err)
	}

	var tok TokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return TokenResponse{}, fmt.Errorf("decode token response: %w", err)
	}
	if tok.Error != "" {
		return TokenResponse{}, fmt.Errorf("%s: %s", tok.Error, tok.ErrorDesc)
	}
	return tok, nil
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
	binary, err := FindChromeBinary()
	if err != nil {
		return exec.Command("open", authURL).Start()
	}

	_ = os.MkdirAll(profileDir, 0o700)

	chromeArgs := []string{
		"--no-first-run",
		"--no-default-browser-check",
		"--use-mock-keychain=false",
		"--new-window",
		// Suppress "Chrome didn't shut down correctly" / "Restore pages?" dialog.
		"--no-restore-last-session",
		"--disable-session-crashed-bubble",
		// Expose a CDP endpoint so the Plane A login can attach to this running
		// instance and navigate a tab without spawning a second Chrome process.
		"--remote-debugging-port=9223",
		`--auto-select-certificate-for-urls={"pattern":"https://login.microsoftonline.com","filter":{"ISSUER":{"CN":"Acme Corp SSO CA G2"}}}`,
		`--auto-select-certificate-for-urls={"pattern":"https://login.microsoft.com","filter":{"ISSUER":{"CN":"Acme Corp SSO CA G2"}}}`,
		`--auto-select-certificate-for-urls={"pattern":"https://certauth.login.microsoftonline.com","filter":{"ISSUER":{"CN":"Acme Corp SSO CA G2"}}}`,
		"--user-data-dir=" + profileDir,
		authURL,
	}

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
// user-data-dir. Sends SIGTERM so Chrome can flush its cookie store cleanly,
// then polls until all matching processes exit before sending SIGKILL to any
// stragglers. Targets only the teamscli-owned profile via the unique
// user-data-dir path.
func closeChromeWindow(profileDir string) {
	pattern := "--user-data-dir=" + profileDir
	_ = exec.Command("pkill", "-TERM", "-f", "--", pattern).Run()

	// Poll until Chrome has fully exited (cookie store flushed to disk).
	// Chrome flushes SQLite WAL on clean shutdown; SIGKILL before that
	// discards all cookies written during the session.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		err := exec.Command("pgrep", "-f", "--", pattern).Run()
		if err != nil {
			// pgrep exit 1 means no matching processes — Chrome has exited.
			return
		}
	}

	// Chrome didn't exit cleanly within 10s — force kill stragglers.
	_ = exec.Command("pkill", "-KILL", "-f", "--", pattern).Run()
}

// FindChromeBinary returns the path to the first Chrome/Chromium/Brave binary
// found on macOS, or an error if none are present.
// CHROME_APP env var (path to the .app bundle or binary) overrides the search.
func FindChromeBinary() (string, error) {
	if p := os.Getenv("CHROME_APP"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/usr/bin/google-chrome",
		"/usr/bin/google-chrome-stable",
		"/usr/bin/chromium-browser",
		"/usr/bin/chromium",
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium-browser", "chromium"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no Chrome, Chromium, or Brave browser found; install Google Chrome or set CHROME_APP")
}
