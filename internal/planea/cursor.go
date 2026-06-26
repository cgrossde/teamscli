package planea

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// cursorRecord is the JSON shape persisted to disk.
// syncState is an opaque URL returned by the server's _metadata.syncState field.
// No PII is stored here — syncState is an opaque server token.
type cursorRecord struct {
	SyncState string    `json:"syncState"`
	SavedAt   time.Time `json:"savedAt"`
}

// cursorPath returns the filesystem path for the profile's activity cursor.
func cursorPath(profile string) string {
	return filepath.Join(os.Getenv("HOME"), ".config", "teamscli", profile, "activity-cursor.json")
}

// LoadCursor returns the persisted syncState for the given profile.
// Returns ("", nil) when no cursor has been saved yet (first run).
func LoadCursor(profile string) (string, error) {
	data, err := os.ReadFile(cursorPath(profile))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var rec cursorRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		// Corrupt file — treat as missing.
		return "", nil
	}
	return rec.SyncState, nil
}

// SaveCursor persists syncState for the given profile.
func SaveCursor(profile, syncState string) error {
	p := cursorPath(profile)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	rec := cursorRecord{
		SyncState: syncState,
		SavedAt:   time.Now().UTC(),
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

// ClearCursor removes the persisted cursor for the given profile (--full reset).
// Returns nil when no cursor exists.
func ClearCursor(profile string) error {
	err := os.Remove(cursorPath(profile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
