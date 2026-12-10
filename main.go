package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cgrossde/teamscli/cmd"
	"github.com/cgrossde/teamscli/internal/chrome"
	"github.com/cgrossde/teamscli/internal/daemon"
	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/output"
	"github.com/cgrossde/teamscli/internal/planea"
)

//go:embed .claude/skills/teamscli/SKILL.md
var skillMD []byte

// errAlreadyPresented is returned by RunE closures that have already written
// their own error to the command's stderr writer. The root error handler
// recognises it and does not print again; the process still exits 1.
var errAlreadyPresented = errors.New("already presented")

// version is set at link time by goreleaser (-X main.version=...).
var version = "dev"

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		os.Exit(1)
	}
}

// run is the testable entry point. stdout and stderr are injected so callers
// (tests, main) control where output goes.
func run(args []string, stdout, stderr io.Writer) error {
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))
	planea.Progress = stderr

	root := buildRoot(stdout, stderr)
	root.SetArgs(args)

	err := root.Execute()
	if err == nil {
		return nil
	}
	if errors.Is(err, errAlreadyPresented) {
		return err
	}
	if errors.Is(err, context.Canceled) {
		output.Print(stdout, stderr, output.Result{
			Stderr:   "interrupted",
			ExitCode: 130,
		})
		return err
	}
	// Unhandled error: present it via Layer 2 so the footer is always present.
	output.Print(stdout, stderr, output.Result{
		Stderr:   err.Error(),
		ExitCode: 1,
	})
	return err
}

// buildRoot constructs the root cobra command and wires every sub-command
// through WrapWithPresenter.
func buildRoot(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "teamscli",
		Short:         "Microsoft Teams CLI for LLM agents",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)

	root.AddGroup(&cobra.Group{ID: "main", Title: "Commands:"})

	// --- auth (subcommands wired inside NewAuthCmd; presenters applied here) ---
	authCmd := cmd.NewAuthCmd(
		makeLoginRunE(stdout, stderr, false),
		makeLoginRunE(stdout, stderr, true),
	)
	// Wrap non-login/reauth subs (status, logout, default, refresh).
	// For daemon, recurse one level to wrap its subcommands (start/stop/status/logs).
	for _, sub := range authCmd.Commands() {
		use := sub.Use
		if use == "login" || use == "reauth" {
			continue
		}
		if use == "daemon" {
			for _, dsub := range sub.Commands() {
				WrapWithPresenter(dsub, stdout, stderr)
			}
			continue
		}
		WrapWithPresenter(sub, stdout, stderr)
	}
	authCmd.GroupID = "main"
	root.AddCommand(authCmd)

	// --- discovery: me, teams, channels, chats ---
	meCmd := cmd.NewMeCmd()
	WrapWithPresenter(meCmd, stdout, stderr)
	meCmd.GroupID = "main"
	root.AddCommand(meCmd)

	teamsCmd := cmd.NewTeamsCmd()
	for _, sub := range teamsCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	if len(teamsCmd.Commands()) == 0 {
		WrapWithPresenter(teamsCmd, stdout, stderr)
	}
	teamsCmd.GroupID = "main"
	root.AddCommand(teamsCmd)

	channelsCmd := cmd.NewChannelsCmd()
	for _, sub := range channelsCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	if len(channelsCmd.Commands()) == 0 {
		WrapWithPresenter(channelsCmd, stdout, stderr)
	}
	channelsCmd.GroupID = "main"
	root.AddCommand(channelsCmd)

	chatsCmd := cmd.NewChatsCmd()
	for _, sub := range chatsCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	if len(chatsCmd.Commands()) == 0 {
		WrapWithPresenter(chatsCmd, stdout, stderr)
	}
	chatsCmd.GroupID = "main"
	root.AddCommand(chatsCmd)

	// --- people ---
	peopleCmd := cmd.NewPeopleCmd()
	WrapWithPresenter(peopleCmd, stdout, stderr)
	peopleCmd.GroupID = "main"
	root.AddCommand(peopleCmd)

	// --- read ---
	readCmd := cmd.NewReadCmd()
	WrapWithPresenter(readCmd, stdout, stderr)
	readCmd.GroupID = "main"
	root.AddCommand(readCmd)

	// --- history ---
	historyCmd := cmd.NewHistoryCmd()
	WrapWithPresenter(historyCmd, stdout, stderr)
	historyCmd.GroupID = "main"
	root.AddCommand(historyCmd)

	// --- search ---
	searchCmd := cmd.NewSearchCmd()
	WrapWithPresenter(searchCmd, stdout, stderr)
	searchCmd.GroupID = "main"
	root.AddCommand(searchCmd)

	// --- activity ---
	activityCmd := cmd.NewActivityCmd()
	WrapWithPresenter(activityCmd, stdout, stderr)
	activityCmd.GroupID = "main"
	root.AddCommand(activityCmd)

	// --- calendar (has subcommands) ---
	calendarCmd := cmd.NewCalendarCmd()
	for _, sub := range calendarCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	if len(calendarCmd.Commands()) == 0 {
		WrapWithPresenter(calendarCmd, stdout, stderr)
	}
	calendarCmd.GroupID = "main"
	root.AddCommand(calendarCmd)

	// --- meetings (has subcommands) ---
	meetingsCmd := cmd.NewMeetingsCmd()
	for _, sub := range meetingsCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	if len(meetingsCmd.Commands()) == 0 {
		WrapWithPresenter(meetingsCmd, stdout, stderr)
	}
	meetingsCmd.GroupID = "main"
	root.AddCommand(meetingsCmd)

	// --- send ---
	sendCmd := cmd.NewSendCmd()
	WrapWithPresenter(sendCmd, stdout, stderr)
	sendCmd.GroupID = "main"
	root.AddCommand(sendCmd)

	// --- reply ---
	replyCmd := cmd.NewReplyCmd()
	WrapWithPresenter(replyCmd, stdout, stderr)
	replyCmd.GroupID = "main"
	root.AddCommand(replyCmd)

	// --- id ---
	idCmd := cmd.NewIDCmd()
	WrapWithPresenter(idCmd, stdout, stderr)
	idCmd.GroupID = "main"

	// --- open ---
	openCmd := cmd.NewOpenCmd()
	WrapWithPresenter(openCmd, stdout, stderr)
	openCmd.GroupID = "main"
	root.AddCommand(openCmd)
	root.AddCommand(idCmd)

	// --- mail (has subcommands) ---
	mailCmd := cmd.NewMailCmd()
	for _, sub := range mailCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	mailCmd.GroupID = "main"
	root.AddCommand(mailCmd)

	// --- live (streaming — inline presenter, not WrapWithPresenter) ---
	// live writes directly to finalOut so the agent sees events in real time.
	// The presenter footer is emitted once at stream end.
	liveCmd := cmd.NewLiveCmd()
	liveCmd.SetOut(stdout)
	liveCmd.SetErr(stderr)
	origLiveRunE := liveCmd.RunE
	liveCmd.RunE = func(c *cobra.Command, args []string) error {
		start := time.Now()
		runErr := origLiveRunE(c, args)
		elapsed := time.Since(start)

		// In JSON mode, no footer (open-ended stream contract).
		if jsonFlag := c.Flags().Lookup("json"); jsonFlag != nil && jsonFlag.Value.String() == "true" {
			if runErr != nil && !errors.Is(runErr, context.Canceled) {
				fmt.Fprintln(stderr, runErr.Error())
				return errAlreadyPresented
			}
			return nil
		}

		exitCode := 0
		stderrStr := ""
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			exitCode = 1
			stderrStr = runErr.Error()
		}
		output.Print(stdout, stderr, output.Result{
			Stderr:   stderrStr,
			ExitCode: exitCode,
			Elapsed:  elapsed,
		})
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			return errAlreadyPresented
		}
		return nil
	}
	liveCmd.GroupID = "main"
	root.AddCommand(liveCmd)

	// --- presence (has subcommands) ---
	presenceCmd := cmd.NewPresenceCmd()
	for _, sub := range presenceCmd.Commands() {
		WrapWithPresenter(sub, stdout, stderr)
	}
	presenceCmd.GroupID = "main"
	root.AddCommand(presenceCmd)

	// --- setup (wizard: auth + skill) — inline presenter like auth login ---
	setupCmd := cmd.NewSetupCmd(skillMD, makeLoginRunE(stdout, stderr, false))
	setupCmd.SetOut(stdout)
	setupCmd.SetErr(stderr)
	origSetupRunE := setupCmd.RunE
	setupCmd.RunE = func(c *cobra.Command, args []string) error {
		start := time.Now()
		runErr := origSetupRunE(c, args)
		exitCode := 0
		stderrStr := ""
		if runErr != nil && !errors.Is(runErr, errAlreadyPresented) {
			exitCode = 1
			stderrStr = runErr.Error()
		}
		output.Print(stdout, stderr, output.Result{
			Stderr:   stderrStr,
			ExitCode: exitCode,
			Elapsed:  time.Since(start),
		})
		if runErr != nil {
			return errAlreadyPresented
		}
		return nil
	}
	setupCmd.GroupID = "main"
	root.AddCommand(setupCmd)

	return root
}

// makeLoginRunE returns a RunE function for the login or reauth subcommand.
// When isReauth is true, the existing keychain entry is deleted first so the
// PKCE flow always runs from scratch.
func makeLoginRunE(stdout, stderr io.Writer, isReauth bool) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, args []string) error {
		profile, err := c.Flags().GetString("profile")
		if err != nil || profile == "" {
			if resolved, rerr := keychain.ResolveDefault(); rerr == nil {
				profile = resolved
			} else {
				profile = "default"
			}
		}

		// Login kills every Chrome process on the teamscli profile when it
		// finishes, which would abort a headless renewal mid-flight.
		unlockChrome, err := chrome.Lock(c.Context(), func() {
			fmt.Fprintln(stderr, "waiting for background token renewal…")
		})
		if err != nil {
			output.Print(c.OutOrStdout(), c.ErrOrStderr(), output.Result{
				Stderr:   fmt.Sprintf("login for profile %q: %v — retry: teamscli auth login --profile %s", profile, err, profile),
				ExitCode: 1,
			})
			return errAlreadyPresented
		}
		defer unlockChrome()

		// Read before reauth deletes the entry: re-logging in without the
		// TEAMSCLI_* variables must keep the profile's client, tenant, and
		// scopes. A missing or unreadable entry means a fresh profile.
		existing, _ := keychain.Load(profile)
		oauthCfg := graph.OAuthConfigFromEnv(graph.OAuthConfigFromEntry(existing))

		if isReauth {
			derr := keychain.WithLock(profile, func() error { return keychain.Delete(profile) })
			if derr != nil && !errors.Is(derr, keychain.ErrNotFound) {
				output.Print(c.OutOrStdout(), c.ErrOrStderr(), output.Result{
					Stderr:   fmt.Sprintf("delete existing credentials: %v — you may need to remove the entry manually", derr),
					ExitCode: 1,
				})
				return errAlreadyPresented
			}
		}

		// whileChromeOpen runs inside graph.Login while Chrome is still alive —
		// the Plane A CDP flow attaches to the same window. planeART captures
		// the refresh token so it can be written to the keychain after Login returns.
		var planeART string
		whileChromeOpen := func(ctx context.Context) error {
			fmt.Fprintf(stdout, "Acquiring Plane A token (Teams internal API)...\n")
			rt, err := planea.PlaneALogin(ctx)
			if err != nil {
				return err
			}
			planeART = rt
			return nil
		}

		start := time.Now()
		entry, loginErr, planeAErr := graph.Login(c.Context(), oauthCfg, profile, whileChromeOpen)
		if loginErr != nil {
			output.Print(c.OutOrStdout(), c.ErrOrStderr(), output.Result{
				Stderr:   fmt.Sprintf("login failed for profile %q: %v", profile, loginErr),
				ExitCode: 1,
				Elapsed:  time.Since(start),
			})
			return errAlreadyPresented
		}

		// Attach the Plane A token before saving so both tokens land in one keychain write.
		if planeAErr != nil {
			fmt.Fprintf(stderr, "warning: Plane A auth failed: %v\n", planeAErr)
			fmt.Fprintf(stderr, "Run `teamscli auth reauth --profile %s` to retry.\n", profile)
		} else {
			entry.PlaneARefreshToken = planeART
			entry.PlaneAAcquiredAt = time.Now().UTC()
		}

		serr := keychain.WithLock(profile, func() error { return keychain.Save(entry) })
		if serr != nil {
			output.Print(c.OutOrStdout(), c.ErrOrStderr(), output.Result{
				Stderr:   fmt.Sprintf("save credentials for profile %q: %v — run: teamscli auth login --profile %s", profile, serr, profile),
				ExitCode: 1,
				Elapsed:  time.Since(start),
			})
			return errAlreadyPresented
		}
		if planeAErr == nil {
			if ferr := planea.ClearNeedsInteractive(profile); ferr != nil {
				fmt.Fprintf(stderr, "warning: %v\n", ferr)
			}
		}
		unlockChrome() // Chrome is closed; don't hold the lock across the daemon prompt

		var planeANote string
		if planeAErr != nil {
			planeANote = " (Plane A: failed — run auth reauth)"
		} else {
			planeANote = " (Plane A: acquired)"
		}

		result := fmt.Sprintf("logged in as %s (profile: %s)%s", entry.Account, entry.Profile, planeANote)
		output.Print(c.OutOrStdout(), c.ErrOrStderr(), output.Result{
			Stdout:  result,
			Elapsed: time.Since(start),
		})

		// Prompt to start the background refresh daemon if not already running.
		// Only prompt when stdout is a terminal (skip in piped/agent usage).
		if fi, err := os.Stdout.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
			s := daemon.GetStatus(entry.Profile)
			if !s.Installed {
				fmt.Fprintf(stdout, "Start background token-refresh daemon? [Y/n] ")
				var answer string
				fmt.Fscanln(os.Stdin, &answer)
				if answer == "" || answer == "y" || answer == "Y" {
					if err := daemon.Install(entry.Profile); err != nil {
						fmt.Fprintf(stderr, "warning: could not start daemon: %v\n", err)
						fmt.Fprintf(stderr, "run manually: teamscli auth daemon start --profile %s\n", entry.Profile)
					} else {
						fmt.Fprintf(stdout, "daemon started (refreshes every 45 min) — teamscli auth daemon status\n")
					}
				}
			}
		}

		return nil
	}
}

// WrapWithPresenter replaces c.RunE with a wrapper that:
//  1. Redirects c's output to an in-memory buffer.
//  2. Overrides the help function to write to finalOut instead of the buffer.
//  3. After the original RunE returns, checks --json: if set, writes the
//     buffer directly to finalOut (bypass Layer 2); otherwise routes through
//     output.Print (Layer 2: overflow, footer, stderr attachment).
func WrapWithPresenter(c *cobra.Command, finalOut, finalErr io.Writer) {
	if c.RunE == nil {
		return
	}

	originalRunE := c.RunE

	origHelp := c.HelpFunc()
	c.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		// Restore writers to final destinations before printing help so the
		// help text is not captured in the buffer.
		cmd.SetOut(finalOut)
		cmd.SetErr(finalErr)
		origHelp(cmd, args)
	})

	c.RunE = func(cmd *cobra.Command, args []string) error {
		// Capture all Layer 1 output into an in-memory buffer.
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)

		start := time.Now()
		runErr := originalRunE(cmd, args)
		elapsed := time.Since(start)

		// Restore writers to final destinations regardless of outcome.
		cmd.SetOut(finalOut)
		cmd.SetErr(finalErr)

		// If the command already handled presentation (errAlreadyPresented),
		// propagate without double-printing.
		if errors.Is(runErr, errAlreadyPresented) {
			return runErr
		}

		captured := buf.String()

		// Check whether --json was set; if so bypass Layer 2 entirely.
		jsonFlag := cmd.Flags().Lookup("json")
		if jsonFlag != nil && jsonFlag.Value.String() == "true" {
			if runErr != nil {
				fmt.Fprintln(finalErr, runErr.Error())
				return errAlreadyPresented
			}
			fmt.Fprint(finalOut, captured)
			return nil
		}

		// Layer 2: collect exit code, merge captured stderr into result.
		exitCode := 0
		var stderrStr string
		if runErr != nil {
			exitCode = 1
			// The buffer may hold partial output (notes, progress lines). Keep
			// it and append the error unless the command already printed it.
			stderrStr = captured
			if stderrStr == "" {
				stderrStr = runErr.Error()
			} else if !strings.Contains(stderrStr, runErr.Error()) {
				stderrStr = strings.TrimRight(stderrStr, "\n") + "\n" + runErr.Error()
			}
			captured = ""
		}

		output.Print(finalOut, finalErr, output.Result{
			Stdout:   captured,
			Stderr:   stderrStr,
			ExitCode: exitCode,
			Elapsed:  elapsed,
		})

		if runErr != nil {
			return errAlreadyPresented
		}
		return nil
	}
}
