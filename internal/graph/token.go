package graph

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// TokenTimeout bounds every token-endpoint POST. Callers hold the keychain
// lock across the request, so a hung connection must not block other
// teamscli processes indefinitely.
const TokenTimeout = 30 * time.Second

// TokenResponse is the JSON payload returned by the Microsoft token endpoint.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
}

// TokenError is a non-2xx response from the AAD token endpoint. Status is
// always set; Code, AADSTS and Desc are empty when the body is not AAD JSON
// (e.g. an HTML 5xx page).
type TokenError struct {
	Status int
	Code   string // OAuth "error" field, e.g. "invalid_grant"
	AADSTS []int  // "error_codes", e.g. [700084]
	Desc   string // "error_description"
}

func (e *TokenError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("token endpoint: HTTP %d", e.Status)
	}
	// AAD descriptions continue with trace/correlation IDs and a timestamp
	// on later lines; the first line carries the AADSTS code and reason.
	desc, _, _ := strings.Cut(e.Desc, "\n")
	return fmt.Sprintf("token endpoint: HTTP %d: %s: %s", e.Status, e.Code, strings.TrimSpace(desc))
}

// HasAADSTS reports whether the response carried the given AADSTS code.
func (e *TokenError) HasAADSTS(code int) bool {
	return slices.Contains(e.AADSTS, code)
}

// DecodeTokenResponse reads a token-endpoint response. Any non-2xx status
// yields a *TokenError, even when the body is not JSON.
func DecodeTokenResponse(resp *http.Response) (TokenResponse, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("read token response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		te := &TokenError{Status: resp.StatusCode}
		var aad struct {
			Error string `json:"error"`
			Codes []int  `json:"error_codes"`
			Desc  string `json:"error_description"`
		}
		if json.Unmarshal(body, &aad) == nil {
			te.Code = aad.Error
			te.AADSTS = aad.Codes
			te.Desc = aad.Desc
		}
		return TokenResponse{}, te
	}

	var tok TokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return TokenResponse{}, fmt.Errorf("decode token response: %w", err)
	}
	return tok, nil
}
