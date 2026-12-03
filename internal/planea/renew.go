package planea

// Headless renewal of the Plane A session.
//
// The Teams web client ID issues SPA refresh tokens with a fixed 24 h life
// counted from the authorization-code exchange. Before that runs out (the
// daemon, via RenewIfAging) or after it has (GetToken, reactively), the PKCE
// flow is replayed with prompt=none in headless Chrome on the teamscli Chrome
// profile; corporate certificate auto-select signs in without user input.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/cgrossde/teamscli/internal/browser"
	"github.com/cgrossde/teamscli/internal/chrome"
	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
)

// ErrInteractiveRequired is returned when AAD answers a prompt=none request
// with interaction_required, login_required or consent_required.
var ErrInteractiveRequired = errors.New("Plane A sign-in needs user interaction")

// reacquireTimeout bounds the headless navigation: ~2–3 s with a warm
// profile, ~20–24 s when the profile has no AAD cookies.
const reacquireTimeout = 45 * time.Second

// RenewIfAging renews the Plane A session in headless Chrome when the stored
// refresh token is missing or was acquired more than maxAge ago. It ignores
// the needs-interactive flag: a login_required may be transient (certificate
// or keychain briefly unavailable), so every daemon run retries. A failure is
// remembered, so later GetToken calls on m do not launch Chrome again.
func (m *TokenManager) RenewIfAging(ctx context.Context, maxAge time.Duration) (renewed bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, err := keychain.Load(m.profile)
	if err != nil {
		return false, fmt.Errorf("load keychain entry for profile %q: %w", m.profile, err)
	}
	aging := func(e keychain.Entry) bool { return needsRenewal(e, maxAge, time.Now()) }
	if !aging(e) {
		return false, nil
	}
	renewed, err = renewSession(ctx, m.profile, aging)
	if err != nil {
		m.renewErr = err
	}
	return renewed, err
}

// needsRenewal reports whether e's Plane A refresh token should be replaced.
// Entries written before PlaneAAcquiredAt existed count as aging.
func needsRenewal(e keychain.Entry, maxAge time.Duration, now time.Time) bool {
	return e.PlaneARefreshToken == "" || e.PlaneAAcquiredAt.IsZero() || now.Sub(e.PlaneAAcquiredAt) >= maxAge
}

// renewSession reacquires the Plane A refresh token under the Chrome lock.
// stale is re-evaluated on the entry reloaded after the lock is taken; when
// another process renewed in the meantime, no Chrome is launched. The caller
// must not hold the keychain lock (lock order is Chrome → keychain).
func renewSession(ctx context.Context, profile string, stale func(keychain.Entry) bool) (renewed bool, err error) {
	unlock, err := chrome.Lock(ctx, func() {
		if Progress != nil {
			fmt.Fprintln(Progress, "waiting for another teamscli Chrome session…")
		}
	})
	if err != nil {
		return false, err
	}
	defer unlock()

	e, err := keychain.Load(profile)
	if err != nil {
		return false, fmt.Errorf("load keychain entry for profile %q: %w", profile, err)
	}
	if !stale(e) {
		return false, nil
	}

	if Progress != nil {
		fmt.Fprintln(Progress, "renewing Plane A session in background Chrome…")
	}
	rt, err := reacquireHeadless(ctx)
	if errors.Is(err, ErrInteractiveRequired) {
		if ferr := setNeedsInteractive(profile); ferr != nil {
			return false, fmt.Errorf("%w (also failed to record it: %v)", interactiveErr(profile, err), ferr)
		}
		return false, interactiveErr(profile, err)
	}
	if err != nil {
		return false, fmt.Errorf("renew Plane A session in headless Chrome: %w — retry; if it persists run: teamscli auth reauth --profile %s", err, profile)
	}

	err = keychain.WithLock(profile, func() error {
		e, err := keychain.Load(profile)
		if err != nil {
			return err
		}
		e.PlaneARefreshToken = rt
		e.PlaneAAcquiredAt = time.Now().UTC()
		e.SavedAt = time.Time{} // Save stamps it
		return keychain.Save(e)
	})
	if err != nil {
		return false, fmt.Errorf("save renewed Plane A token for profile %q: %w", profile, err)
	}
	if err := ClearNeedsInteractive(profile); err != nil {
		return true, err
	}
	return true, nil
}

// reacquireHeadless runs the Plane A PKCE flow in headless Chrome and returns
// the new refresh token. The caller must hold chrome.Lock.
func reacquireHeadless(ctx context.Context) (string, error) {
	verifier, challenge, err := graph.GenerateVerifier()
	if err != nil {
		return "", fmt.Errorf("generate Plane A PKCE verifier: %w", err)
	}
	fragment, err := captureRedirectFragment(ctx, chrome.ProfileDir(), buildPlaneAAuthorizeURL(ScopeSpaces, challenge))
	if err != nil {
		return "", err
	}
	code, err := parseRedirectFragment(fragment)
	if err != nil {
		return "", err
	}
	return exchangePlaneACode(ctx, code, verifier, ScopeSpaces)
}

// captureRedirectFragment navigates headless Chrome on profileDir to authURL
// and returns the fragment of the final redirect to planeARedirectURI. That
// request is paused and failed, so the Teams web app (and its prompts) never
// loads.
func captureRedirectFragment(ctx context.Context, profileDir, authURL string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, reacquireTimeout)
	defer cancel()

	cdpCtx, cdpCancel, err := browser.NewChromeContext(ctx, profileDir, true)
	if err != nil {
		return "", fmt.Errorf("start headless Chrome: %w", err)
	}
	defer cdpCancel()

	redirect := make(chan string, 1)
	chromedp.ListenTarget(cdpCtx, func(ev any) {
		paused, ok := ev.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		select {
		case redirect <- paused.Request.URL + paused.Request.URLFragment:
		default:
		}
		// Listeners must not block the event loop.
		go func() {
			_ = chromedp.Run(cdpCtx, fetch.FailRequest(paused.RequestID, network.ErrorReasonAborted))
		}()
	})

	err = chromedp.Run(cdpCtx,
		fetch.Enable().WithPatterns([]*fetch.RequestPattern{{
			URLPattern:   planeARedirectURI + "*",
			RequestStage: fetch.RequestStageRequest,
		}}),
		chromedp.ActionFunc(func(ctx context.Context) error {
			// The final request is aborted on purpose, so the navigation's
			// own error text is meaningless; only CDP failures count.
			_, _, _, _, err := page.Navigate(authURL).Do(ctx)
			return err
		}),
	)
	if err != nil {
		return "", fmt.Errorf("navigate headless Chrome to the authorize URL: %w", err)
	}

	select {
	case target := <-redirect:
		_, fragment, ok := strings.Cut(target, "#")
		if !ok {
			return "", fmt.Errorf("Plane A redirect carried no fragment: %s", target)
		}
		return fragment, nil
	case <-ctx.Done():
		return "", fmt.Errorf("no Plane A redirect within %s: %w", reacquireTimeout, ctx.Err())
	}
}

// buildPlaneAAuthorizeURL returns the AAD authorize URL for the Plane A PKCE
// flow. prompt=none makes AAD redirect with error=… instead of showing UI.
func buildPlaneAAuthorizeURL(scope, challenge string) string {
	q := url.Values{}
	q.Set("client_id", PlaneAClientID)
	q.Set("response_type", "code")
	q.Set("response_mode", "fragment")
	q.Set("redirect_uri", planeARedirectURI)
	q.Set("scope", scope)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("prompt", "none")
	return "https://login.microsoftonline.com/common/oauth2/v2.0/authorize?" + q.Encode()
}

// parseRedirectFragment returns the authorization code from the redirect
// fragment (code=…&session_state=… or error=…&error_description=…).
func parseRedirectFragment(fragment string) (string, error) {
	params, err := url.ParseQuery(fragment)
	if err != nil {
		return "", fmt.Errorf("parse Plane A redirect fragment: %w", err)
	}
	if errCode := params.Get("error"); errCode != "" {
		desc, _, _ := strings.Cut(params.Get("error_description"), "\n")
		switch errCode {
		case "interaction_required", "login_required", "consent_required":
			return "", fmt.Errorf("%w: %s: %s", ErrInteractiveRequired, errCode, strings.TrimSpace(desc))
		}
		return "", fmt.Errorf("Plane A auth error %s: %s", errCode, strings.TrimSpace(desc))
	}
	code := params.Get("code")
	if code == "" {
		return "", fmt.Errorf("Plane A redirect fragment missing code (got: %s)", fragment)
	}
	return code, nil
}

// exchangePlaneACode redeems an authorization code obtained for scope and
// verifies that the refresh token also covers every other Plane A scope.
func exchangePlaneACode(ctx context.Context, code, verifier, scope string) (string, error) {
	tok, err := postPlaneAToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {planeARedirectURI},
		"client_id":     {PlaneAClientID},
		"code_verifier": {verifier},
		"scope":         {scope},
	})
	if err != nil {
		return "", fmt.Errorf("Plane A token exchange: %w", err)
	}
	for _, s := range AllPlaneAScopes {
		if s == scope {
			continue
		}
		if _, err := redeemRefreshToken(ctx, tok.RefreshToken, s); err != nil {
			return "", fmt.Errorf("Plane A scope verification (%s): %w", scopeShortName(s), err)
		}
	}
	return tok.RefreshToken, nil
}

// needsInteractivePath is the flag file set when headless renewal hit
// interaction_required. While it exists, foreground commands do not launch
// Chrome; only a successful renewal (headless or `auth reauth`) removes it.
func needsInteractivePath(profile string) string {
	return filepath.Join(os.Getenv("HOME"), ".config", "teamscli", profile, "needs-interactive")
}

// NeedsInteractive reports whether the profile's Plane A session is waiting
// for an interactive `auth reauth`.
func NeedsInteractive(profile string) bool {
	_, err := os.Stat(needsInteractivePath(profile))
	return err == nil
}

func setNeedsInteractive(profile string) error {
	p := needsInteractivePath(profile)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// ClearNeedsInteractive removes the needs-interactive flag. Call it only after
// a renewed Plane A refresh token has been saved.
func ClearNeedsInteractive(profile string) error {
	if err := os.Remove(needsInteractivePath(profile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear needs-interactive flag: %w", err)
	}
	return nil
}
