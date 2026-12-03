package planea

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
)

// ErrNotFound is returned when a Plane A lookup returns an empty result set.
var ErrNotFound = errors.New("planea: not found")

// ShortProfile is one entry from /api/mt/{region}/beta/users/fetchShortProfile.
type ShortProfile struct {
	UserPrincipalName string `json:"userPrincipalName"`
	Email             string `json:"email"`
	DisplayName       string `json:"displayName"`
	GivenName         string `json:"givenName"`
	Surname           string `json:"surname"`
	JobTitle          string `json:"jobTitle,omitempty"`
	Department        string `json:"department,omitempty"`
	UserLocation      string `json:"userLocation,omitempty"`
	CompanyName       string `json:"companyName,omitempty"`
	TenantName        string `json:"tenantName,omitempty"`
	UserType          string `json:"userType,omitempty"`
	MRI               string `json:"mri"`
	ObjectID          string `json:"objectId"`
}

// UserSearchHit is one row from /api/mt/{region}/beta/users/searchV2.
type UserSearchHit struct {
	ObjectID          string `json:"objectId"`
	ObjectType        string `json:"objectType"`
	DisplayName       string `json:"displayName"`
	UserPrincipalName string `json:"userPrincipalName"`
	Email             string `json:"email"`
	Mail              string `json:"mail"`
	Department        string `json:"department,omitempty"`
}

type userSearchResponse struct {
	Value []UserSearchHit `json:"value"`
}

// SearchUsers searches the Teams directory and keeps directory users only.
// searchV2 also returns groups, bots and other object types.
func SearchUsers(ctx context.Context, c *Client, region, query string) ([]UserSearchHit, error) {
	path := fmt.Sprintf("/api/mt/%s/beta/users/searchV2", url.PathEscape(region))
	var resp userSearchResponse
	if err := c.Post(ctx, path, query, &resp); err != nil {
		return nil, fmt.Errorf("searchV2: %w", err)
	}
	users := resp.Value[:0]
	for _, hit := range resp.Value {
		if hit.ObjectType == "User" {
			users = append(users, hit)
		}
	}
	return users, nil
}

// OrgChartEntry is one entry from /api/mt/{region}/beta/users/{mri}/orgChart.
// ManagerLevel == 0 marks a direct report; 1 the user's direct manager;
// 2..N the skip-level managers up the chain.
type OrgChartEntry struct {
	DisplayName        string `json:"displayName"`
	UserPrincipalName  string `json:"userPrincipalName"`
	Email              string `json:"email"`
	JobTitle           string `json:"jobTitle,omitempty"`
	Department         string `json:"department,omitempty"`
	UserLocation       string `json:"userLocation,omitempty"`
	CompanyName        string `json:"companyName,omitempty"`
	MRI                string `json:"mri"`
	ObjectID           string `json:"objectId"`
	ManagerLevel       int    `json:"managerLevel,omitempty"`
	UserClassification string `json:"userClassification,omitempty"`
}

// shortProfileResponse is the raw JSON shape for fetchShortProfile.
type shortProfileResponse struct {
	Value []ShortProfile `json:"value"`
}

// orgChartResponse is the raw JSON shape for the orgChart endpoint.
type orgChartResponse struct {
	Value []OrgChartEntry `json:"value"`
}

// FetchShortProfile resolves emailOrMRI via the Plane A short-profile endpoint.
// emailOrMRI may be a UPN, email, or 8:orgid:<guid> MRI; the endpoint accepts
// any of them in the request array under isMailAddress=true.
// Returns ErrNotFound when the response value array is empty.
func FetchShortProfile(ctx context.Context, c *Client, region, emailOrMRI string) (ShortProfile, error) {
	path := fmt.Sprintf(
		"/api/mt/%s/beta/users/fetchShortProfile?isMailAddress=true&enableGuest=true&skypeTeamsInfo=true",
		url.PathEscape(region),
	)
	req := []string{emailOrMRI}
	var resp shortProfileResponse
	if err := c.Post(ctx, path, req, &resp); err != nil {
		return ShortProfile{}, fmt.Errorf("fetchShortProfile: %w", err)
	}
	if len(resp.Value) == 0 {
		return ShortProfile{}, ErrNotFound
	}
	return resp.Value[0], nil
}

// FetchOrgChart returns the flat org-chart array for the user identified by mri.
// Entries are sorted ascending by ManagerLevel before return so the renderer
// never has to re-sort. The endpoint requires an MRI, not a UPN.
// Returns nil, nil when the response value array is empty or the endpoint 404s.
func FetchOrgChart(ctx context.Context, c *Client, region, mri string) ([]OrgChartEntry, error) {
	path := fmt.Sprintf(
		"/api/mt/%s/beta/users/%s/orgChart",
		url.PathEscape(region),
		url.PathEscape(mri),
	)
	var resp orgChartResponse
	if err := c.Get(ctx, path, &resp); err != nil {
		var he *HTTPError
		if errors.As(err, &he) && he.StatusCode == 404 {
			// No org chain for this user (service accounts, etc.) — treat as empty.
			return nil, nil
		}
		return nil, fmt.Errorf("orgChart: %w", err)
	}
	if len(resp.Value) == 0 {
		return nil, nil
	}
	sort.SliceStable(resp.Value, func(i, j int) bool {
		return resp.Value[i].ManagerLevel < resp.Value[j].ManagerLevel
	})
	return resp.Value, nil
}

// forcedAvailabilityRequest is the JSON body for PUT /v1/me/forceavailability/.
type forcedAvailabilityRequest struct {
	Availability string `json:"availability"`
	Activity     string `json:"activity"`
}

// ForceAvailability sets the user's Teams presence via the internal
// forceavailability endpoint used by the Teams web client for manual status
// overrides (Busy, DND, Away, Appear offline, etc.).
//
// Valid availability/activity pairs:
//
//	"Busy"          / "Busy"
//	"DoNotDisturb"  / "DoNotDisturb"
//	"Away"          / "Away"
//	"Offline"       / "OffWork"
//
// The change is persistent (no expiry unlike Graph setPresence) until the
// user or another call overrides it, or the Teams client resets it on sign-in.
// To clear a forced availability, call ForceAvailability with availability=""
// which sends a DELETE to /v1/me/forceavailability/.
func ForceAvailability(ctx context.Context, c *Client, availability, activity string) error {
	const path = "/v1/me/forceavailability/"
	if availability == "" {
		// Clear forced availability — Teams uses DELETE for this.
		_, err := c.doRaw(ctx, "DELETE", path, nil)
		if err != nil {
			return fmt.Errorf("forceavailability clear: %w", err)
		}
		return nil
	}
	body := forcedAvailabilityRequest{
		Availability: availability,
		Activity:     activity,
	}
	if err := c.Do(ctx, "PUT", path, body, nil); err != nil {
		return fmt.Errorf("forceavailability: %w", err)
	}
	return nil
}

// PresenceResult is the response from GET /v1/me/presence.
type PresenceResult struct {
	Availability       string `json:"availability"`
	Activity           string `json:"activity"`
	DeviceType         string `json:"deviceType,omitempty"`
	LastActive         string `json:"lastActiveTime,omitempty"`
	ForcedAvailability *struct {
		Availability string `json:"availability"`
		Activity     string `json:"activity"`
		Expiry       string `json:"expiry,omitempty"`
	} `json:"forcedAvailability,omitempty"`
	CalendarData *struct {
		IsOutOfOffice bool `json:"isOutOfOffice"`
	} `json:"calendarData,omitempty"`
}

// GetPresence returns the authenticated user's current presence.
// Uses the ScopePresence token via GET /v1/me/presence on presence.teams.microsoft.com.
func GetPresence(ctx context.Context, c *Client) (PresenceResult, error) {
	var result PresenceResult
	if err := c.Get(ctx, "/v1/me/presence", &result); err != nil {
		return PresenceResult{}, fmt.Errorf("get presence: %w", err)
	}
	return result, nil
}
