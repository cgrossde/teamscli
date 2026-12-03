package planea

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
)

func TestClassifyTokenErr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want tokenAction
	}{
		{"transport", context.DeadlineExceeded, actionTransient},
		{"wrapped transport", fmt.Errorf("POST: %w", context.DeadlineExceeded), actionTransient},
		{"server JSON", &graph.TokenError{Status: 503, Code: "server_error"}, actionTransient},
		{"server non JSON", &graph.TokenError{Status: 502}, actionTransient},
		{"device compliance", &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{53000}}, actionBlocked},
		{"conditional access wins over invalid grant", &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{53003}}, actionBlocked},
		{"SPA expiry", &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{700084}}, actionRenewable},
		{"revoked grant", &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{50173}}, actionRenewable},
		{"MFA", &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{50076}}, actionRenewable},
		{"security challenge", &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{50158}}, actionRenewable},
		{"interaction required", &graph.TokenError{Status: 400, Code: "interaction_required"}, actionRenewable},
		{"invalid client", &graph.TokenError{Status: 401, Code: "invalid_client"}, actionFail},
		{"bad request", &graph.TokenError{Status: 400, Code: "invalid_request"}, actionFail},
		{"decode success response", errors.New("decode token response: bad json"), actionTransient},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyTokenErr(tc.err); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRecover_ReturnsRememberedRenewalFailure(t *testing.T) {
	renewErr := fmt.Errorf("%w: headless renewal failed", ErrInteractiveRequired)
	m := &TokenManager{profile: "teamscli-test-renew-memo", renewErr: renewErr}
	expired := &graph.TokenError{Status: 400, Code: "invalid_grant", AADSTS: []int{700084}}

	if _, err := m.recover(context.Background(), ScopeSpaces, "rt", expired); !errors.Is(err, renewErr) {
		t.Fatalf("got %v, want remembered renewal error", err)
	}
}

func TestNeedsRenewal(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		e    keychain.Entry
		want bool
	}{
		{"missing token", keychain.Entry{PlaneAAcquiredAt: now}, true},
		{"legacy timestamp", keychain.Entry{PlaneARefreshToken: "rt"}, true},
		{"young", keychain.Entry{PlaneARefreshToken: "rt", PlaneAAcquiredAt: now.Add(-11 * time.Hour)}, false},
		{"threshold", keychain.Entry{PlaneARefreshToken: "rt", PlaneAAcquiredAt: now.Add(-12 * time.Hour)}, true},
		{"old", keychain.Entry{PlaneARefreshToken: "rt", PlaneAAcquiredAt: now.Add(-23 * time.Hour)}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsRenewal(tc.e, 12*time.Hour, now); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseRedirectFragment(t *testing.T) {
	code, err := parseRedirectFragment("code=abc&session_state=def")
	if err != nil || code != "abc" {
		t.Fatalf("success: code=%q err=%v", code, err)
	}
	for _, oauthCode := range []string{"interaction_required", "login_required", "consent_required"} {
		_, err := parseRedirectFragment("error=" + oauthCode + "&error_description=user+action")
		if !errors.Is(err, ErrInteractiveRequired) {
			t.Errorf("%s: got %v, want ErrInteractiveRequired", oauthCode, err)
		}
	}
	_, err = parseRedirectFragment("error=access_denied&error_description=AADSTS53003")
	if err == nil || errors.Is(err, ErrInteractiveRequired) {
		t.Errorf("access_denied: got %v, want non-interactive error", err)
	}
}
