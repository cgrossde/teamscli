package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cgrossde/teamscli/internal/keychain"
)

// NewSetupCmd builds the setup wizard.
// skillContent is the //go:embed bytes from main.go.
// loginRunE is the RunE from auth login — passed in so setup can invoke the
// full PKCE flow without duplicating the browser/Plane A logic.
func NewSetupCmd(skillContent []byte, loginRunE func(*cobra.Command, []string) error) *cobra.Command {
	var (
		profile        string
		uninstallSkill bool
	)

	c := &cobra.Command{
		Use:   "setup",
		Short: "First-time setup: authenticate and install the Claude skill",
		Long: `Guided setup in two steps:
  1. Authenticate with Microsoft Teams (skipped if already logged in)
  2. Install the embedded Claude skill into ~/.claude/skills/teamscli/SKILL.md`,
		Example: `  teamscli setup
  teamscli setup --uninstall-skill`,
		RunE: func(c *cobra.Command, args []string) error {
			out := c.OutOrStdout()

			// Standalone uninstall short-circuits the wizard.
			if uninstallSkill {
				return uninstallSkillFile(out)
			}

			fmt.Fprintln(out, "Welcome to teamscli — let's get you set up.")

			// ── Step 1: Auth ──────────────────────────────────────────────────
			setupDivider(out, "Step 1 of 2 — Authentication")

			if _, err := keychain.ResolveDefault(); err == nil {
				// Already have credentials — verify they're usable.
				fmt.Fprintln(out, "✓ Already authenticated. Run `teamscli auth status` to check expiry.")
				fmt.Fprintln(out, "  Re-run `teamscli auth reauth` if your token has expired.")
			} else {
				fmt.Fprintln(out, "No credentials found. Starting authentication...")
				fmt.Fprintln(out, "(This will open a browser window for Microsoft SSO.)")
				fmt.Fprintln(out)

				// Synthesise a minimal command so loginRunE can read --profile.
				loginCmd := &cobra.Command{}
				loginCmd.SetContext(c.Context())
				loginCmd.Flags().String("profile", profile, "")
				if err := loginRunE(loginCmd, nil); err != nil {
					return err
				}
			}

			// ── Step 2: Skill ─────────────────────────────────────────────────
			setupDivider(out, "Step 2 of 2 — Claude Skill")

			if len(skillContent) == 0 {
				fmt.Fprintln(out, "No embedded skill content — skipping.")
			} else {
				if err := promptAndInstallSkill(out, skillContent); err != nil {
					return err
				}
			}

			// ── Done ─────────────────────────────────────────────────────────
			setupDivider(out, "Done!")
			fmt.Fprintln(out, "Try:")
			fmt.Fprintln(out, "  teamscli me")
			fmt.Fprintln(out, "  teamscli calendar today")
			return nil
		},
	}

	c.Flags().StringVar(&profile, "profile", "", "Profile name (default: \"default\")")
	c.Flags().BoolVar(&uninstallSkill, "uninstall-skill", false, "Remove the installed skill and exit")
	return c
}

// setupDivider prints a visual section separator.
func setupDivider(out interface{ Write([]byte) (int, error) }, title string) {
	fmt.Fprintf(out, "\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n%s\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n\n", title)
}

// promptYesNoDefault prints label to stderr and reads a y/n answer from stdin.
// Returns defaultYes when the user presses Enter without typing.
func promptYesNoDefault(label string, defaultYes bool) bool {
	fmt.Fprint(os.Stderr, label)
	scanner := bufio.NewScanner(os.Stdin)
	if scanner.Scan() {
		answer := strings.TrimSpace(strings.ToLower(scanner.Text()))
		if answer == "" {
			return defaultYes
		}
		return answer == "y" || answer == "yes"
	}
	return defaultYes
}
