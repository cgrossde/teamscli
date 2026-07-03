package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/spf13/cobra"
)

// NewAuthCmd builds the auth command group. loginRunE and reauthRunE are injected
// so callers (main.go) can wire the interactive browser-based flows without
// pulling that logic into this package.
func NewAuthCmd(
	loginRunE func(*cobra.Command, []string) error,
	reauthRunE func(*cobra.Command, []string) error,
) *cobra.Command {
	auth := &cobra.Command{
		Use:   "auth",
		Short: "Manage authentication profiles",
	}

	// login
	login := &cobra.Command{
		Use:   "login",
		Short: "Authenticate and save a new profile",
		RunE:  loginRunE,
	}
	login.Flags().String("profile", "", "Profile name to save credentials under")
	auth.AddCommand(login)

	// reauth
	reauth := &cobra.Command{
		Use:   "reauth",
		Short: "Re-authenticate an existing profile",
		RunE:  reauthRunE,
	}
	reauth.Flags().String("profile", "", "Profile to re-authenticate")
	auth.AddCommand(reauth)

	// status
	status := &cobra.Command{
		Use:   "status",
		Short: "Show saved profile(s)",
		RunE: func(c *cobra.Command, args []string) error {
			profile, _ := c.Flags().GetString("profile")
			out, err := AuthStatus(profile)
			if err != nil {
				return err
			}
			fmt.Fprintln(c.OutOrStdout(), out)
			return nil
		},
	}
	status.Flags().String("profile", "", "Limit output to one profile")
	auth.AddCommand(status)

	// logout
	logout := &cobra.Command{
		Use:   "logout",
		Short: "Remove a saved profile",
		RunE: func(c *cobra.Command, args []string) error {
			profile, _ := c.Flags().GetString("profile")
			out, err := AuthLogout(profile)
			if err != nil {
				return err
			}
			fmt.Fprintln(c.OutOrStdout(), out)
			return nil
		},
	}
	logout.Flags().String("profile", "", "Profile to remove (default: resolved default)")
	auth.AddCommand(logout)

	// default
	dflt := &cobra.Command{
		Use:   "default",
		Short: "Get or set the default profile",
		RunE: func(c *cobra.Command, args []string) error {
			profile, _ := c.Flags().GetString("profile")
			out, err := AuthDefault(profile)
			if err != nil {
				return err
			}
			fmt.Fprintln(c.OutOrStdout(), out)
			return nil
		},
	}
	dflt.Flags().String("profile", "", "Profile to set as default; omit to print current default")
	auth.AddCommand(dflt)

	// refresh
	refresh := &cobra.Command{
		Use:   "refresh",
		Short: "Refresh the access token for a profile",
		RunE: func(c *cobra.Command, args []string) error {
			profile, _ := c.Flags().GetString("profile")
			out, err := AuthRefresh(profile)
			if err != nil {
				return err
			}
			fmt.Fprintln(c.OutOrStdout(), out)
			return nil
		},
	}
	refresh.Flags().String("profile", "", "Profile to refresh (default: resolved default)")
	auth.AddCommand(refresh)

	// daemon
	auth.AddCommand(NewDaemonCmd())

	return auth
}

// ---------------------------------------------------------------------------
// Layer 1 — pure functions, no direct I/O
// ---------------------------------------------------------------------------

// AuthStatus returns a human-readable summary of one or all saved profiles.
// No side-effects; all I/O is via return values.
func AuthStatus(profile string) (string, error) {
	if profile != "" {
		e, err := keychain.Load(profile)
		if err != nil {
			if errors.Is(err, keychain.ErrNotFound) {
				return "", fmt.Errorf("profile %q not found — run: teamscli auth login --profile %s", profile, profile)
			}
			return "", err
		}
		return formatEntry(e), nil
	}

	entries, corrupt, err := keychain.List()
	if err != nil {
		return "", err
	}
	if len(entries) == 0 && len(corrupt) == 0 {
		return "no saved profiles — run: teamscli auth login", nil
	}

	var sb strings.Builder
	for i, e := range entries {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(formatEntry(e))
	}
	for _, name := range corrupt {
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "profile: %s\n  (corrupt — run: teamscli auth login --profile %s)", name, name)
	}
	return sb.String(), nil
}

// AuthLogout deletes the credential for profile (resolved via ResolveDefault when empty).
func AuthLogout(profile string) (string, error) {
	if profile == "" {
		var err error
		profile, err = keychain.ResolveDefault()
		if err != nil {
			return "", fmt.Errorf("no profile specified and no default set — run: teamscli auth logout --profile <name>")
		}
	}
	if err := keychain.Delete(profile); err != nil {
		if errors.Is(err, keychain.ErrNotFound) {
			return "", fmt.Errorf("profile %q not found — run: teamscli auth status to list profiles", profile)
		}
		return "", err
	}
	return "logged out: " + profile, nil
}

// AuthDefault gets or sets the default profile.
// Non-empty profile → set; empty → get.
func AuthDefault(profile string) (string, error) {
	if profile != "" {
		if err := keychain.SetDefault(profile); err != nil {
			return "", err
		}
		return "default profile set to: " + profile, nil
	}

	name, err := keychain.GetDefault()
	if err != nil {
		if errors.Is(err, keychain.ErrNotFound) {
			return "no default set — run: teamscli auth default --profile <name>", nil
		}
		return "", err
	}
	return name, nil
}

// AuthRefresh exchanges the stored refresh token for a new access token and
// persists the updated entry. profile is resolved via ResolveDefault when empty.
// On Plane A failure the function still exits 0 with a diagnostic line; Graph
// failure is fatal.
func AuthRefresh(profile string) (string, error) {
	if profile == "" {
		var err error
		profile, err = keychain.ResolveDefault()
		if err != nil {
			return "", fmt.Errorf("no profile specified and no default set — run: teamscli auth refresh --profile <name>")
		}
	}

	entry, err := keychain.Load(profile)
	if err != nil {
		if errors.Is(err, keychain.ErrNotFound) {
			return "", fmt.Errorf("profile %q not found — run: teamscli auth login --profile %s", profile, profile)
		}
		return "", err
	}

	updated, err := graph.Refresh(graph.OAuthConfigFromEnv(), entry)
	if err != nil {
		return "", fmt.Errorf("refresh failed: %w — run: teamscli auth reauth --profile %s", err, profile)
	}

	// Carry over Plane A refresh token from the original entry (graph.Refresh
	// only touches Graph fields).
	updated.PlaneARefreshToken = entry.PlaneARefreshToken

	if err := keychain.Save(updated); err != nil {
		return "", fmt.Errorf("token refreshed but could not save: %w", err)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "refreshed: %s (expires %s)", profile, updated.ExpiresAt.Format("2006-01-02 15:04"))

	// Attempt to refresh all Plane A scopes; non-fatal on failure.
	if updated.PlaneARefreshToken != "" {
		tm := planea.NewTokenManager(profile)
		planeAErrs := refreshPlaneAScopes(tm)
		if planeAErrs != "" {
			fmt.Fprintf(&sb, "\nPlane A refresh: %s", planeAErrs)
		} else {
			fmt.Fprintf(&sb, "\nPlane A: refreshed")
		}
	}

	return sb.String(), nil
}

// refreshPlaneAScopes attempts to refresh all Plane A scopes and returns a
// diagnostic string describing any failures (empty string = all ok).
func refreshPlaneAScopes(tm *planea.TokenManager) string {
	ctx := context.Background()
	var errs []string
	for _, scope := range planea.AllPlaneAScopes {
		if _, err := tm.GetToken(ctx, scope); err != nil {
			errs = append(errs, err.Error())
			break // all scopes share the same refresh token; one failure = all fail
		}
	}
	return strings.Join(errs, "; ")
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// formatEntry renders a single keychain.Entry in the canonical status block,
// including a Plane A section when planea_refresh_token is present.
func formatEntry(e keychain.Entry) string {
	now := time.Now()
	diff := e.ExpiresAt.Sub(now)

	var expiryHint string
	switch {
	case diff < 0:
		expiryHint = "(expired)"
	case diff < time.Hour:
		mins := int(diff.Minutes())
		expiryHint = fmt.Sprintf("(in %dm)", mins)
	default:
		hours := int(diff.Hours())
		expiryHint = fmt.Sprintf("(in %dh)", hours)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb,
		"profile: %s\naccount: %s\nexpires: %s %s\nsaved:   %s",
		e.Profile,
		e.Account,
		e.ExpiresAt.Format("2006-01-02 15:04"),
		expiryHint,
		e.SavedAt.Format("2006-01-02 15:04"),
	)

	// Plane A block — shown when the second PKCE flow has been completed.
	if e.PlaneARefreshToken != "" {
		fmt.Fprintf(&sb, "\nplane-a: acquired")
	} else {
		fmt.Fprintf(&sb, "\nplane-a: not yet acquired (unlocks org chart, title, department) — run: teamscli auth reauth --profile %s", e.Profile)
	}

	return sb.String()
}
