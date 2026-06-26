package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/cgrossde/teamscli/internal/planea/trouter"
	"github.com/spf13/cobra"
)

// NewPresenceCmd returns the "presence" parent command.
func NewPresenceCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "presence",
		Short: "Manage your Teams presence status",
		Long: `Manage your Microsoft Teams presence status.

Subcommands: set, get.`,
	}
	c.AddCommand(newPresenceSetCmd())
	c.AddCommand(newPresenceGetCmd())
	return c
}

// presenceState describes one supported presence state.
type presenceState struct {
	availability string // Plane A forceavailability value; empty for Trouter-only states
	activity     string
	description  string
}

var presenceStates = map[string]presenceState{
	"active":  {availability: "Available", activity: "Available", description: "Available (green)"},
	"busy":    {availability: "Busy", activity: "Busy", description: "Busy (red)"},
	"dnd":     {availability: "DoNotDisturb", activity: "DoNotDisturb", description: "Do not disturb (red, notifications silenced)"},
	"away":    {availability: "Away", activity: "Away", description: "Away (yellow)"},
	"offline": {availability: "Offline", activity: "OffWork", description: "Appear offline (grey)"},
}

// newPresenceSetCmd returns the "presence set <state>" subcommand.
func newPresenceSetCmd() *cobra.Command {
	var profile string

	c := &cobra.Command{
		Use:   "set <state>",
		Short: "Set your Teams presence status",
		Long: `Set your Teams presence status.

Accepted states:
  active   — Available (green); sets forcedAvailability when currently offline/forced,
             then always sends Trouter user.activity to register device activity
  busy     — Busy (red)
  dnd      — Do not disturb (red, notifications silenced)
  away     — Away (yellow)
  offline  — Appear offline (grey)

busy, dnd, away, and offline are set via the Teams forceavailability endpoint
(same mechanism as the Teams client dropdown). The change persists until
overridden by another call or a Teams client sign-in.

Requires Plane A credentials. Run: teamscli auth login --profile <profile>`,
		Example: `  teamscli presence set active
  teamscli presence set busy
  teamscli presence set dnd
  teamscli presence set offline --profile work`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			state := args[0]
			ps, ok := presenceStates[state]
			if !ok {
				return fmt.Errorf("invalid state %q; accepted: active, busy, dnd, away, offline", state)
			}

			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			pc := planea.NewClient(profile)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			if state == "active" {
				// For active: check whether there is a forced override that would
				// suppress the Trouter signal (e.g. Offline set via forceavailability).
				// If so, clear it first by setting Available/Available via REST.
				cur, err := planea.GetPresence(ctx, pc)
				if err == nil && cur.ForcedAvailability != nil &&
					cur.ForcedAvailability.Availability != "Available" {
					_ = planea.ForceAvailability(ctx, pc, ps.availability, ps.activity)
				}
				// Always send Trouter user.activity to register device activity.
				tm := planea.NewTokenManager(profile)
				stm := planea.NewSkypeTokenManager(tm)
				tp := trouter.NewPlaneATokenProvider(tm, stm)
				tc := trouter.NewClient(profile, tp)
				if err := tc.SetPresence(ctx, "active"); err != nil {
					return fmt.Errorf("set presence: %w\nRun: teamscli auth login --profile %s", err, profile)
				}
			} else {
				if err := planea.ForceAvailability(ctx, pc, ps.availability, ps.activity); err != nil {
					return fmt.Errorf("set presence: %w\nRun: teamscli auth login --profile %s", err, profile)
				}
			}

			fmt.Fprintf(c.OutOrStdout(), "presence set to %s\n", state)
			return nil
		},
	}

	c.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	return c
}
// newPresenceGetCmd returns the "presence get" subcommand.
func newPresenceGetCmd() *cobra.Command {
	var profile string
	var asJSON bool

	c := &cobra.Command{
		Use:   "get",
		Short: "Get your current Teams presence status",
		Long: `Get your current Teams presence status via the Plane A presence endpoint.

Shows availability, activity, any forced override, and whether you are in an OOF period.

Requires Plane A credentials. Run: teamscli auth login --profile <profile>`,
		Example: `  teamscli presence get
  teamscli presence get --json`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			if profile == "" {
				var err error
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			pc := planea.NewClient(profile)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			p, err := planea.GetPresence(ctx, pc)
			if err != nil {
				return fmt.Errorf("get presence: %w\nRun: teamscli auth login --profile %s", err, profile)
			}

			if asJSON {
				out := map[string]any{
					"availability": p.Availability,
					"activity":     p.Activity,
				}
				if p.DeviceType != "" {
					out["deviceType"] = p.DeviceType
				}
				if p.LastActive != "" {
					out["lastActiveTime"] = p.LastActive
				}
				if p.ForcedAvailability != nil {
					out["forcedAvailability"] = p.ForcedAvailability
				}
				if p.CalendarData != nil {
					out["calendarData"] = p.CalendarData
				}
				return json.NewEncoder(c.OutOrStdout()).Encode(out)
			}

			fmt.Fprintf(c.OutOrStdout(), "Availability: %s\n", p.Availability)
			fmt.Fprintf(c.OutOrStdout(), "Activity:     %s\n", p.Activity)
			if p.ForcedAvailability != nil {
				fmt.Fprintf(c.OutOrStdout(), "Forced:       %s / %s", p.ForcedAvailability.Availability, p.ForcedAvailability.Activity)
				if p.ForcedAvailability.Expiry != "" && p.ForcedAvailability.Expiry != "9999-12-31T23:59:59.9999999Z" {
					fmt.Fprintf(c.OutOrStdout(), " (until %s)", p.ForcedAvailability.Expiry)
				}
				fmt.Fprintln(c.OutOrStdout())
			}
			if p.CalendarData != nil && p.CalendarData.IsOutOfOffice {
				fmt.Fprintln(c.OutOrStdout(), "OOF:          yes")
			}
			if p.DeviceType != "" {
				fmt.Fprintf(c.OutOrStdout(), "Device:       %s\n", p.DeviceType)
			}
			return nil
		},
	}

	c.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	c.Flags().BoolVar(&asJSON, "json", false, "emit JSON output")
	return c
}
