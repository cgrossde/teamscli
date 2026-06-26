package cmd

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/cgrossde/teamscli/internal/daemon"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// NewDaemonCmd returns the daemon command with subcommands start/stop/status/logs.
func NewDaemonCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Manage the background token-refresh daemon",
		Long: `Manage a launchd agent that silently refreshes your Teams token every 45 minutes.

The daemon runs 'teamscli auth refresh' on a schedule so your token never
expires mid-session. One agent is installed per profile.`,
	}
	cmd.AddCommand(
		newDaemonStartCmd(),
		newDaemonStopCmd(),
		newDaemonStatusCmd(),
		newDaemonLogsCmd(),
	)
	return cmd
}

// ── start ───────────────────────────────────────────────────────────────────

func newDaemonStartCmd() *cobra.Command {
	var profile string

	cmd := &cobra.Command{
		Use:   "start",
		Short: "Install and start the token-refresh daemon",
		Example: `  teamscli auth daemon start
  teamscli auth daemon start --profile work`,
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			if err := daemon.Install(profile); err != nil {
				return fmt.Errorf("install daemon: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "daemon started for profile %q (refreshes every 45 min)\n→ teamscli auth daemon status --profile %s\n", profile, profile)
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	return cmd
}

// ── stop ────────────────────────────────────────────────────────────────────

func newDaemonStopCmd() *cobra.Command {
	var profile string

	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop and remove the token-refresh daemon",
		Example: `  teamscli auth daemon stop
  teamscli auth daemon stop --profile work`,
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			if err := daemon.Remove(profile); err != nil {
				return fmt.Errorf("remove daemon: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "daemon stopped and removed for profile %q\n", profile)
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	return cmd
}

// ── status ──────────────────────────────────────────────────────────────────

func newDaemonStatusCmd() *cobra.Command {
	var profile string

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show daemon status",
		Example: `  teamscli auth daemon status
  teamscli auth daemon status --profile work`,
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			s := daemon.GetStatus(profile)
			fmt.Fprintln(c.OutOrStdout(), daemon.FormatStatus(s))
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	return cmd
}

// ── logs ────────────────────────────────────────────────────────────────────

func newDaemonLogsCmd() *cobra.Command {
	var profile string
	var follow bool
	var lines int

	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show daemon refresh logs",
		Example: `  teamscli auth daemon logs
  teamscli auth daemon logs --follow
  teamscli auth daemon logs --lines 50`,
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}

			logPath := daemon.LogPath(profile)
			if _, err := os.Stat(logPath); os.IsNotExist(err) {
				return fmt.Errorf("no log file found at %s\nhas the daemon been started? run: teamscli auth daemon start --profile %s", logPath, profile)
			}

			nStr := fmt.Sprintf("%d", lines)
			var cmd *exec.Cmd
			if follow {
				cmd = exec.Command("tail", "-n", nStr, "-f", logPath)
			} else {
				cmd = exec.Command("tail", "-n", nStr, logPath)
			}
			cmd.Stdout = c.OutOrStdout()
			cmd.Stderr = c.ErrOrStderr()
			return cmd.Run()
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow log output")
	cmd.Flags().IntVarP(&lines, "lines", "n", 20, "number of lines to show")
	return cmd
}
