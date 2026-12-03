// Package daemon manages a launchd agent that silently refreshes teamscli
// tokens before they expire. One agent is installed per profile; the label
// is "de.chris-labs.teamscli.<profile>".
//
// The agent runs `teamscli auth refresh --profile <profile>` every 45 minutes.
// Access tokens last 1 hour; refreshing at 45 min keeps a buffer of 15 min.
// The refresh_token lasts ~90 days and is itself renewed on every refresh call.
package daemon

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"github.com/cgrossde/teamscli/internal/chrome"
)

const (
	intervalSeconds = 45 * 60 // 45 minutes
	logDir          = "~/Library/Logs/teamscli"
	exConfig        = 78 // EX_CONFIG: launchd reports it when the program cannot be spawned
)

// plistTemplate is the launchd agent property list template.
var plistTemplate = template.Must(template.New("plist").Funcs(template.FuncMap{
	"xml": func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	},
}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>{{.Label}}</string>
	<key>ProgramArguments</key>
	<array>
		<string>{{.Binary}}</string>
		<string>auth</string>
		<string>refresh</string>
		<string>--profile</string>
		<string>{{.Profile}}</string>
	</array>
	<key>StartInterval</key>
	<integer>{{.Interval}}</integer>
	<key>RunAtLoad</key>
	<true/>
	<key>StandardOutPath</key>
	<string>{{.LogFile}}</string>
	<key>StandardErrorPath</key>
	<string>{{.LogFile}}</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>{{.Path}}</string>
		{{- if .CertIssuer}}
		<key>{{.CertIssuerEnv}}</key>
		<string>{{xml .CertIssuer}}</string>
		{{- end}}
	</dict>
</dict>
</plist>
`))

type plistData struct {
	Label    string
	Binary   string
	Profile  string
	Interval int
	LogFile  string
	Path     string
	// CertIssuer is forwarded so the daemon's headless Chrome auto-selects
	// the same client certificate as the installing shell.
	CertIssuer    string
	CertIssuerEnv string
}

// Label returns the launchd label for a given profile.
func Label(profile string) string {
	return "de.chris-labs.teamscli." + profile
}

// PlistPath returns the path to the launchd plist file for a given profile.
func PlistPath(profile string) string {
	return filepath.Join(
		os.Getenv("HOME"), "Library", "LaunchAgents",
		Label(profile)+".plist",
	)
}

// LogPath returns the log file path for a given profile.
func LogPath(profile string) string {
	home := os.Getenv("HOME")
	return filepath.Join(home, "Library", "Logs", "teamscli", profile+"-refresh.log")
}

// Install writes the launchd plist and loads it with launchctl.
// If a plist already exists for this profile it is replaced and reloaded.
func Install(profile string) error {
	// The $PATH result is kept unresolved: for Homebrew it is the stable shim
	// (/opt/homebrew/bin/teamscli), whose versioned target changes on upgrade.
	binary, err := exec.LookPath("teamscli")
	if err != nil {
		// Fallback: use the running binary.
		binary, err = os.Executable()
		if err != nil {
			return fmt.Errorf("locate teamscli binary: %w", err)
		}
	}
	if !filepath.IsAbs(binary) {
		if binary, err = filepath.Abs(binary); err != nil {
			return fmt.Errorf("resolve teamscli binary path: %w", err)
		}
	}

	logFile := LogPath(profile)
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}

	plistPath := PlistPath(profile)

	data := plistData{
		Label:    Label(profile),
		Binary:   binary,
		Profile:  profile,
		Interval: intervalSeconds,
		LogFile:  logFile,
		Path:     os.Getenv("PATH"),

		CertIssuer:    os.Getenv(chrome.CertIssuerEnv),
		CertIssuerEnv: chrome.CertIssuerEnv,
	}

	var buf strings.Builder
	if err := plistTemplate.Execute(&buf, data); err != nil {
		return fmt.Errorf("render plist: %w", err)
	}

	// Unload first if already installed (ignore errors — not loaded is fine).
	_ = exec.Command("launchctl", "unload", plistPath).Run()

	if err := os.WriteFile(plistPath, []byte(buf.String()), 0o644); err != nil {
		return fmt.Errorf("write plist %s: %w", plistPath, err)
	}

	if out, err := exec.Command("launchctl", "load", plistPath).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl load: %w\n%s", err, out)
	}

	return nil
}

// Remove unloads and deletes the launchd plist for a given profile.
func Remove(profile string) error {
	plistPath := PlistPath(profile)

	if _, err := os.Stat(plistPath); os.IsNotExist(err) {
		return fmt.Errorf("daemon not installed for profile %q", profile)
	}

	if out, err := exec.Command("launchctl", "unload", plistPath).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl unload: %w\n%s", err, out)
	}

	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove plist: %w", err)
	}

	return nil
}

// Status describes the state of the daemon for a given profile.
type Status struct {
	Profile   string
	Installed bool
	Loaded    bool // launchctl knows the label
	Running   bool
	PID       int
	LastExit  int // exit code of the last run; negative = killed by that signal
	// Binary is the program recorded in the plist; BinaryMissing is set when
	// it no longer exists (go clean, moved checkout, uninstalled cask).
	Binary        string
	BinaryMissing bool
	PlistPath     string
	LogPath       string
}

// GetStatus returns the current daemon status for a given profile.
func GetStatus(profile string) Status {
	plistPath := PlistPath(profile)
	s := Status{
		Profile:   profile,
		PlistPath: plistPath,
		LogPath:   LogPath(profile),
	}

	if _, err := os.Stat(plistPath); os.IsNotExist(err) {
		return s
	}
	s.Installed = true

	if out, err := exec.Command("plutil", "-extract", "ProgramArguments.0", "raw", "-o", "-", plistPath).Output(); err == nil {
		s.Binary = strings.TrimSpace(string(out))
		if _, err := os.Stat(s.Binary); err != nil {
			s.BinaryMissing = true
		}
	}

	// With a label argument launchctl prints a plist dictionary instead of the
	// table, so list everything and pick the matching row.
	if out, err := exec.Command("launchctl", "list").Output(); err == nil {
		if row, ok := findLaunchctlRow(string(out), Label(profile)); ok {
			s.Loaded = true
			s.PID = row.pid
			s.Running = row.pid > 0
			s.LastExit = row.lastExit
		}
	}

	return s
}

type launchctlRow struct {
	pid      int // 0 when not running
	lastExit int
}

// findLaunchctlRow parses `launchctl list` output ("PID\tStatus\tLabel" rows)
// and returns the row for label. PID is "-" when the job is not running;
// Status is the decoded exit code, negative when killed by a signal.
func findLaunchctlRow(out, label string) (launchctlRow, bool) {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) != 3 || fields[2] != label {
			continue
		}
		var row launchctlRow
		if fields[0] != "-" {
			row.pid, _ = strconv.Atoi(fields[0])
		}
		if fields[1] != "-" {
			row.lastExit, _ = strconv.Atoi(fields[1])
		}
		return row, true
	}
	return launchctlRow{}, false
}

// FormatStatus renders a Status as human-readable text.
func FormatStatus(s Status) string {
	if !s.Installed {
		return fmt.Sprintf("daemon not installed for profile %q\n→ teamscli auth daemon start --profile %s", s.Profile, s.Profile)
	}

	reinstall := fmt.Sprintf("→ teamscli auth daemon stop --profile %s && teamscli auth daemon start --profile %s", s.Profile, s.Profile)
	var state, hint string
	switch {
	case s.BinaryMissing:
		state = "broken — binary not found: " + s.Binary
		hint = reinstall
	case s.Running:
		state = fmt.Sprintf("running (pid %d)", s.PID)
	case !s.Loaded:
		state = "not loaded by launchd"
		hint = reinstall
	case s.LastExit == exConfig:
		state = fmt.Sprintf("last run failed (exit %d: launchd could not start the program)", s.LastExit)
		hint = reinstall
	case s.LastExit != 0:
		// An ordinary refresh failure (e.g. offline); the log has the cause.
		state = fmt.Sprintf("last run failed (exit %d)", s.LastExit)
	default:
		state = "loaded"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "profile:  %s\nstate:    %s\ninterval: every %d min\nplist:    %s\nlogs:     %s",
		s.Profile, state, intervalSeconds/60, s.PlistPath, s.LogPath)
	if hint != "" {
		fmt.Fprintf(&sb, "\n%s", hint)
	}
	fmt.Fprintf(&sb, "\n→ teamscli auth daemon logs --profile %s", s.Profile)
	return sb.String()
}
