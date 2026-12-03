package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/cgrossde/teamscli/internal/keychain"
)

func TestFormatEntry_PlaneAStates(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	base := keychain.Entry{
		Profile:   "work",
		Account:   "alice.smith@contoso.com",
		ExpiresAt: now.Add(time.Hour),
		SavedAt:   now.Add(-time.Hour),
	}
	tests := []struct {
		name        string
		entry       keychain.Entry
		interactive bool
		want        string
	}{
		{"missing", base, false, "plane-a: not yet acquired"},
		{"interactive", base, true, "plane-a: needs interactive login"},
		{"legacy", func() keychain.Entry {
			e := base
			e.PlaneARefreshToken = "rt"
			return e
		}(), false, "plane-a: acquired (age unknown; renews on the next daemon run)"},
		{"aged", func() keychain.Entry {
			e := base
			e.PlaneARefreshToken = "rt"
			e.PlaneAAcquiredAt = now.Add(-6*time.Hour - 30*time.Minute)
			return e
		}(), false, "plane-a: acquired 6h ago, renews at 12h"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatEntry(tc.entry, tc.interactive, now); !strings.Contains(got, tc.want) {
				t.Errorf("output:\n%s\nwant substring %q", got, tc.want)
			}
		})
	}
}
