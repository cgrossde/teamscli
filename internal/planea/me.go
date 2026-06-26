package planea

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// snapshotTTL is how long a cached me-snapshot is considered fresh.
const snapshotTTL = 7 * 24 * time.Hour

// defaultRegion is used for the first-ever me-snapshot call, before the real
// region is known.  For SAP (and most European tenants) "emea" is correct.
// If it is wrong the call will fail and the user will see a clear error;
// they should run `auth reauth` which re-fetches the snapshot.
const defaultRegion = "emea"

// MeSnapshot is the subset of the Plane A me-response we persist.
// It is cached to ~/.config/teamscli/<profile>/planea-snapshot.json.
type MeSnapshot struct {
	MRI          string            `json:"mri"`
	TenantID     string            `json:"tenantId,omitempty"`
	Region       string            `json:"region"`
	DisplayName  string            `json:"displayName,omitempty"`
	FetchedAt    time.Time         `json:"fetchedAt"`
	// ChannelTeams maps each known channel native ID to the CSA team thread ID
	// that owns it.  Populated from the teams array in the CSA me response.
	// The CSA team ID format (e.g. "19:…@thread.skype") differs from the
	// Graph GUID format used everywhere else — callers must use this map when
	// building CSA channel paths.
	ChannelTeams map[string]string `json:"channelTeams,omitempty"`
}

// meResponse is the raw JSON shape returned by the Plane A me endpoint.
// Only the fields we need are decoded; the full response is much larger.
type meResponse struct {
	UserDetails struct {
		MRI         string `json:"mri"`
		TenantID    string `json:"tenantId"`
		DisplayName string `json:"displayName"`
	} `json:"userDetails"`
	Region string `json:"region"`
	// Older response shape: region at top level or inside a different key.
	// Some tenants return it as "serviceEndpointRegion".
	ServiceEndpointRegion string `json:"serviceEndpointRegion,omitempty"`
	// Teams array — decoded just enough to build the channel→team mapping.
	Teams []meTeam `json:"teams"`
}

type meTeam struct {
	ID       string      `json:"id"`
	Channels []meChannel `json:"channels"`
}

type meChannel struct {
	ID string `json:"id"`
}

// SnapshotManager fetches and caches the Plane A me-snapshot.
type SnapshotManager struct {
	profile string
	client  *Client
}

// NewSnapshotManager creates a SnapshotManager for the given profile and client.
func NewSnapshotManager(profile string, client *Client) *SnapshotManager {
	return &SnapshotManager{profile: profile, client: client}
}

// Get returns the cached snapshot if fresh, otherwise fetches a new one.
func (s *SnapshotManager) Get(ctx context.Context) (MeSnapshot, error) {
	path := snapshotPath(s.profile)

	if snap, err := loadSnapshot(path); err == nil && time.Since(snap.FetchedAt) < snapshotTTL {
		return snap, nil
	}

	return s.Refresh(ctx)
}

// Refresh always fetches a new snapshot from Plane A and caches it.
func (s *SnapshotManager) Refresh(ctx context.Context) (MeSnapshot, error) {
	// Bootstrap with default region; if the tenant is in a different region the
	// call may fail — the user will need to `auth reauth` with a known region.
	region := defaultRegion
	if cached, err := loadSnapshot(snapshotPath(s.profile)); err == nil && cached.Region != "" {
		region = cached.Region
	}

	path := fmt.Sprintf("/api/csa/%s/api/v3/teams/users/me?isPrefetch=false&enableMembershipSummary=true", region)

	var raw meResponse
	if err := s.client.Get(ctx, path, &raw); err != nil {
		return MeSnapshot{}, fmt.Errorf("fetch Plane A me snapshot: %w", err)
	}

	// Resolve region from the response; prefer the top-level field.
	resolvedRegion := raw.Region
	if resolvedRegion == "" {
		resolvedRegion = raw.ServiceEndpointRegion
	}
	if resolvedRegion == "" {
		resolvedRegion = region // keep the bootstrap value
	}

	// Build channel→team mapping from the teams array.
	channelTeams := make(map[string]string, 64)
	for _, t := range raw.Teams {
		for _, ch := range t.Channels {
			if ch.ID != "" && t.ID != "" {
				channelTeams[ch.ID] = t.ID
			}
		}
	}

	snap := MeSnapshot{
		MRI:          raw.UserDetails.MRI,
		TenantID:     raw.UserDetails.TenantID,
		DisplayName:  raw.UserDetails.DisplayName,
		Region:       resolvedRegion,
		FetchedAt:    time.Now().UTC(),
		ChannelTeams: channelTeams,
	}

	if err := saveSnapshot(snapshotPath(s.profile), snap); err != nil {
		// Non-fatal: caller still gets a valid snapshot.
		_ = err
	}

	return snap, nil
}

// snapshotPath returns the on-disk path for the profile's planea snapshot.
func snapshotPath(profile string) string {
	return filepath.Join(os.Getenv("HOME"), ".config", "teamscli", profile, "planea-snapshot.json")
}

func loadSnapshot(path string) (MeSnapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return MeSnapshot{}, err
	}
	var s MeSnapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return MeSnapshot{}, err
	}
	return s, nil
}

func saveSnapshot(path string, s MeSnapshot) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
