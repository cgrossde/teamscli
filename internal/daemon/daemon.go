// Package daemon manages a launchd agent that silently refreshes teamscli
// tokens before they expire. One agent is installed per profile; the label
// is "de.chris-labs.teamscli.<profile>".
//
// The agent runs `teamscli auth refresh --profile <profile>` every 45 minutes.
// Access tokens last 1 hour; refreshing at 45 min keeps a buffer of 15 min.
// The refresh_token lasts ~90 days and is itself renewed on every refresh call.
package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
	"time"
)

const (
	intervalSeconds = 45 * 60 // 45 minutes
	logDir          = "~/Library/Logs/teamscli"
)

// plistTemplate is the launchd agent property list template.
var plistTemplate = template.Must(template.New("plist").Parse(`<?xml version="1.0" encoding="UTF-8"?>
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
	binary, err := exec.LookPath("teamscli")
	if err != nil {
		// Fallback: use the running binary.
		binary, err = os.Executable()
		if err != nil {
			return fmt.Errorf("locate teamscli binary: %w", err)
		}
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		return fmt.Errorf("resolve teamscli binary path: %w", err)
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
	Running   bool
	PID       int
	PlistPath string
	LogPath   string
	NextRun   time.Time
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

	// Ask launchctl for the PID.
	out, err := exec.Command("launchctl", "list", Label(profile)).Output()
	if err != nil {
		return s
	}

	// Output format: "PID\tLastExit\tLabel\n"
	// PID is "-" when not running.
	line := strings.TrimSpace(string(out))
	fields := strings.Fields(line)
	if len(fields) >= 1 && fields[0] != "-" {
		var pid int
		if _, err := fmt.Sscanf(fields[0], "%d", &pid); err == nil {
			s.PID = pid
			s.Running = pid > 0
		}
	}

	return s
}

// FormatStatus renders a Status as human-readable text.
func FormatStatus(s Status) string {
	if !s.Installed {
		return fmt.Sprintf("daemon not installed for profile %q\n→ teamscli auth daemon start --profile %s", s.Profile, s.Profile)
	}
	state := "loaded"
	if s.Running {
		state = fmt.Sprintf("running (pid %d)", s.PID)
	}
	return fmt.Sprintf(
		"profile:  %s\nstate:    %s\ninterval: every %d min\nplist:    %s\nlogs:     %s\n→ teamscli auth daemon logs --profile %s",
		s.Profile, state, intervalSeconds/60, s.PlistPath, s.LogPath, s.Profile,
	)
}
