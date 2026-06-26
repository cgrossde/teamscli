package trouter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// endpointPath returns the on-disk path for the profile's persistent endpoint UUID.
func endpointPath(profile string) string {
	return filepath.Join(os.Getenv("HOME"), ".config", "teamscli", profile, "planea-endpoint")
}

// LoadOrGenerateEndpoint returns the persistent endpoint UUID for the profile.
// If no file exists yet, a new UUIDv4 is generated and saved for future runs.
func LoadOrGenerateEndpoint(profile string) (string, error) {
	path := endpointPath(profile)
	data, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(data))
		if isValidUUID(id) {
			return id, nil
		}
	}
	// Generate a new endpoint UUID.
	id := uuid.New().String()
	if err := saveEndpoint(path, id); err != nil {
		// Non-fatal: use the generated ID for this session even if we can't persist.
		return id, nil
	}
	return id, nil
}

func saveEndpoint(path, id string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("trouter/endpoint: mkdir: %w", err)
	}
	return os.WriteFile(path, []byte(id+"\n"), 0o600)
}

// isValidUUID reports whether s is a valid UUID (any version).
func isValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
