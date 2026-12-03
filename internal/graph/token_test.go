package graph

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/keychain"
)

// serveToken starts a fake token endpoint and returns an OAuthConfig whose
// TokenURL points at it.
func serveToken(t *testing.T, status int, body string) OAuthConfig {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return OAuthConfig{ClientID: defaultClientID, Scopes: defaultScopes, TokenURL: ts.URL}
}

func decode(t *testing.T, status int, body string) (TokenResponse, error) {
	t.Helper()
	rec := httptest.NewRecorder()
	rec.WriteHeader(status)
	rec.WriteString(body)
	return DecodeTokenResponse(rec.Result())
}

func TestDecodeTokenResponse_AADError(t *testing.T) {
	_, err := decode(t, 400, `{"error":"invalid_grant","error_description":"AADSTS700084: The refresh token was issued to a single page app.\r\nTrace ID: 11112222-3333-4444-5555-666677778888","error_codes":[700084]}`)
	var te *TokenError
	if !errors.As(err, &te) {
		t.Fatalf("got %T %v, want *TokenError", err, err)
	}
	if te.Status != 400 || te.Code != "invalid_grant" || !te.HasAADSTS(700084) {
		t.Errorf("got %+v", te)
	}
	if strings.Contains(te.Error(), "Trace ID") {
		t.Errorf("Error() should keep only the first description line: %q", te.Error())
	}
}

func TestDecodeTokenResponse_HTML5xxKeepsStatus(t *testing.T) {
	_, err := decode(t, 503, `<html><body>Service Unavailable</body></html>`)
	var te *TokenError
	if !errors.As(err, &te) {
		t.Fatalf("got %T %v, want *TokenError", err, err)
	}
	if te.Status != 503 || te.Code != "" {
		t.Errorf("got %+v, want Status 503 and no code", te)
	}
}

func TestDecodeTokenResponse_Success(t *testing.T) {
	tok, err := decode(t, 200, `{"access_token":"at","refresh_token":"rt","expires_in":3600}`)
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "at" || tok.RefreshToken != "rt" || tok.ExpiresIn != 3600 {
		t.Errorf("got %+v", tok)
	}
}

func TestRefresh_PreservesNonGraphFields(t *testing.T) {
	cfg := serveToken(t, 200, `{"access_token":"new-at","refresh_token":"new-rt","expires_in":3600}`)
	acquired := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	in := keychain.Entry{
		Profile:            "work",
		Account:            "alice.smith@contoso.com",
		AccessToken:        "old-at",
		RefreshToken:       "old-rt",
		SavedAt:            time.Now(),
		PlaneARefreshToken: "planea-rt",
		PlaneAAcquiredAt:   acquired,
	}

	out, err := Refresh(cfg, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.AccessToken != "new-at" || out.RefreshToken != "new-rt" {
		t.Errorf("Graph fields not updated: %+v", out)
	}
	if out.PlaneARefreshToken != "planea-rt" || !out.PlaneAAcquiredAt.Equal(acquired) || out.Account != in.Account || out.Profile != in.Profile {
		t.Errorf("non-Graph fields lost: %+v", out)
	}
	if !out.SavedAt.IsZero() {
		t.Errorf("SavedAt = %v, want zero so Save stamps it", out.SavedAt)
	}
}

func TestRefresh_EmptyRefreshTokenKeepsOld(t *testing.T) {
	cfg := serveToken(t, 200, `{"access_token":"new-at","expires_in":3600}`)
	out, err := Refresh(cfg, keychain.Entry{Profile: "work", RefreshToken: "old-rt"})
	if err != nil {
		t.Fatal(err)
	}
	if out.RefreshToken != "old-rt" {
		t.Errorf("RefreshToken = %q, want old-rt", out.RefreshToken)
	}
}

func TestRefresh_ErrorMessages(t *testing.T) {
	t.Run("invalid_grant suggests login", func(t *testing.T) {
		cfg := serveToken(t, 400, `{"error":"invalid_grant","error_codes":[70008]}`)
		_, err := Refresh(cfg, keychain.Entry{Profile: "work", RefreshToken: "rt"})
		if err == nil || !strings.Contains(err.Error(), "teamscli auth login --profile work") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("server error keeps cause, no login hint", func(t *testing.T) {
		cfg := serveToken(t, 502, `bad gateway`)
		_, err := Refresh(cfg, keychain.Entry{Profile: "work", RefreshToken: "rt"})
		var te *TokenError
		if !errors.As(err, &te) || te.Status != 502 {
			t.Fatalf("got %v, want wrapped *TokenError 502", err)
		}
		if strings.Contains(err.Error(), "auth login") {
			t.Errorf("transient error should not suggest login: %v", err)
		}
	})
}
