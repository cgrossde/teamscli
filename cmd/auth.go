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
		return formatEntry(e, planea.NeedsInteractive(e.Profile), time.Now()), nil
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
		sb.WriteString(formatEntry(e, planea.NeedsInteractive(e.Profile), time.Now()))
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

	var updated keychain.Entry
	err := keychain.WithLock(profile, func() error {
		entry, err := keychain.Load(profile)
		if err != nil {
			if errors.Is(err, keychain.ErrNotFound) {
				return fmt.Errorf("profile %q not found — run: teamscli auth login --profile %s", profile, profile)
			}
			return err
		}
		// Profiles created by the configurable-OAuth flow carry their client,
		// tenant, and scopes; prefer them so refresh works without the
		// environment that performed login.
		cfg := graph.OAuthConfigFromEnv()
		if stored, ok := graph.OAuthConfigFromEntry(entry); ok {
			cfg = stored
		}
		if updated, err = graph.Refresh(cfg, entry); err != nil {
			return err
		}
		if err := keychain.Save(updated); err != nil {
			return fmt.Errorf("token refreshed but could not save: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "refreshed: %s (expires %s)", profile, updated.ExpiresAt.Format("2006-01-02 15:04"))

	// Plane A is non-fatal. Renewal runs even for entries without a Plane A
	// token, which heals profiles whose token was lost.
	ctx := context.Background()
	tm := planea.NewTokenManager(profile)
	renewed, err := tm.RenewIfAging(ctx, planeARenewAge)
	switch {
	case err != nil:
		fmt.Fprintf(&sb, "\nPlane A renewal: %v", err)
	case renewed:
		fmt.Fprintf(&sb, "\nPlane A: session renewed in headless Chrome")
	}
	if planeAErrs := refreshPlaneAScopes(ctx, tm); planeAErrs != "" {
		fmt.Fprintf(&sb, "\nPlane A refresh: %s", planeAErrs)
	} else {
		fmt.Fprintf(&sb, "\nPlane A: refreshed")
	}

	return sb.String(), nil
}

// planeARenewAge is when the daemon replaces the Plane A refresh token. AAD
// kills it 24 h after the authorization-code exchange; renewing at 12 h leaves
// ~15 runs of the 45-minute daemon to retry.
const planeARenewAge = 12 * time.Hour

// refreshPlaneAScopes attempts to refresh all Plane A scopes and returns a
// diagnostic string describing any failures (empty string = all ok).
func refreshPlaneAScopes(ctx context.Context, tm *planea.TokenManager) string {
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
// ending with the Plane A session state.
func formatEntry(e keychain.Entry, needsInteractive bool, now time.Time) string {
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
	if e.ClientID != "" {
		fmt.Fprintf(&sb, "\nclient:  %s", e.ClientID)
	}
	if e.TenantID != "" {
		fmt.Fprintf(&sb, "\ntenant:  %s", e.TenantID)
	}

	switch {
	case needsInteractive:
		fmt.Fprintf(&sb, "\nplane-a: needs interactive login — run: teamscli auth reauth --profile %s", e.Profile)
	case e.PlaneARefreshToken == "":
		fmt.Fprintf(&sb, "\nplane-a: not yet acquired (unlocks org chart, title, department) — run: teamscli auth reauth --profile %s", e.Profile)
	case e.PlaneAAcquiredAt.IsZero():
		fmt.Fprintf(&sb, "\nplane-a: acquired (age unknown; renews on the next daemon run)")
	default:
		fmt.Fprintf(&sb, "\nplane-a: acquired %s ago, renews at %dh", formatAge(now.Sub(e.PlaneAAcquiredAt)), int(planeARenewAge.Hours()))
	}

	return sb.String()
}

// formatAge renders d as "45m" below an hour, else whole hours ("6h").
func formatAge(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}
