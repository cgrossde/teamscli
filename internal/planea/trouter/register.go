package trouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
)

const registrarBase = "https://teams.microsoft.com/registrar/prod/V2/registrations"

// registration describes one app-route entry to POST to the Trouter registrar.
type registration struct {
	AppID          string `json:"appId"`
	TemplateKey    string `json:"templateKey"`
	Path           string `json:"path"`
	RegistrationID string `json:"registrationId"`
	NodeID         string `json:"nodeId,omitempty"`
	ProductContext string `json:"productContext,omitempty"`
}

// registrationResult is the subset of the registrar response we use.
type registrationResult struct {
	// TTL is the registration lifetime in seconds (typically 86400 = 24 h).
	TTL int `json:"ttl"`
}

// registrationDef holds the static parameters for one app-route registration.
type registrationDef struct {
	appID       string
	templateKey string
	// pathSuffix is appended to surl; empty means surl itself is the path.
	pathSuffix string
}

// registrations is the ordered list of app-route registrations Trouter expects.
// The plan specifies 3 (non-personal / corporate branch):
//  1. NextGenCalling
//  2. SkypeSpacesWeb
//  3. TeamsCDLWebWorker  ← must be last
var registrationDefs = []registrationDef{
	{
		appID:       "NextGenCalling",
		templateKey: "DesktopNgc_2.3:SkypeNgc",
		pathSuffix:  "NGCallManagerWin",
	},
	{
		appID:       "SkypeSpacesWeb",
		templateKey: "SkypeSpacesWeb_2.3",
		pathSuffix:  "SkypeSpacesWeb",
	},
	{
		appID:       "TeamsCDLWebWorker",
		templateKey: "TeamsCDLWebWorker_2.1",
		pathSuffix:  "", // uses surl directly
	},
}

// registerAll sends the three app-route registrations to the Trouter registrar.
// epid is the persistent per-profile endpoint UUID (reused as the CDL worker registrationId).
// skypeToken is the current X-Skypetoken.
// surl is the base URL returned by the Trouter negotiate step.
//
// Returns the TTL from the CDL worker registration (the "last" registration that
// all event delivery depends on). On partial failure, the error identifies which step failed.
func registerAll(ctx context.Context, hc *http.Client, epid, skypeToken, surl string) (ttlSec int, err error) {
	for i, def := range registrationDefs {
		path := surl
		if def.pathSuffix != "" {
			path = surl + def.pathSuffix
		}
		// The CDL worker reuses the persistent endpoint ID as its registrationId.
		// Other registrations get a fresh UUID per call.
		var regID string
		if def.appID == "TeamsCDLWebWorker" {
			regID = epid
		} else {
			regID = uuid.New().String()
		}
		reg := registration{
			AppID:          def.appID,
			TemplateKey:    def.templateKey,
			Path:           path,
			RegistrationID: regID,
		}
		var result registrationResult
		if rerr := postRegistration(ctx, hc, skypeToken, reg, &result); rerr != nil {
			return 0, fmt.Errorf("trouter/register[%d] %s: %w", i, def.appID, rerr)
		}
		if def.appID == "TeamsCDLWebWorker" {
			ttlSec = result.TTL
		}
	}
	if ttlSec == 0 {
		ttlSec = 86400 // default 24 h if server omitted it
	}
	return ttlSec, nil
}

func postRegistration(ctx context.Context, hc *http.Client, skypeToken string, reg registration, out *registrationResult) error {
	body, err := json.Marshal(reg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registrarBase, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Skypetoken", skypeToken)
	req.Header.Set("User-Agent", teamsUA)
	req.Header.Set("Referer", "https://teams.cloud.microsoft/")
	req.Header.Set("Origin", "https://teams.cloud.microsoft")

	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("POST registration: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("registrar HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	if out != nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, out)
	}
	return nil
}

// teamsUA mirrors the value used by the Plane A client.
const teamsUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Teams/24.8.0.0 Chrome/120.0.6099.199 Safari/537.36"

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// scheduleReregistration returns a channel that fires once at ttl/2, signalling
// that the caller should re-register all routes.
func scheduleReregistration(ttlSec int) <-chan time.Time {
	if ttlSec <= 0 {
		ttlSec = 86400
	}
	half := time.Duration(ttlSec/2) * time.Second
	return time.After(half)
}
