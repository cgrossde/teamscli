package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const launchctlListOutput = "PID\tStatus\tLabel\n" +
	"-\t0\tcom.apple.SafariHistoryServiceAgent\n" +
	"4242\t0\tde.chris-labs.teamscli.running\n" +
	"-\t0\tde.chris-labs.teamscli.ok\n" +
	"-\t78\tde.chris-labs.teamscli.config\n" +
	"-\t-9\tde.chris-labs.teamscli.killed\n"

func TestFindLaunchctlRow(t *testing.T) {
	tests := []struct {
		label    string
		found    bool
		pid      int
		lastExit int
	}{
		{"de.chris-labs.teamscli.running", true, 4242, 0},
		{"de.chris-labs.teamscli.ok", true, 0, 0},
		{"de.chris-labs.teamscli.config", true, 0, 78},
		{"de.chris-labs.teamscli.killed", true, 0, -9},
		{"de.chris-labs.teamscli.absent", false, 0, 0},
		// A label that is a prefix of another must not match it.
		{"de.chris-labs.teamscli", false, 0, 0},
	}
	for _, tc := range tests {
		row, ok := findLaunchctlRow(launchctlListOutput, tc.label)
		if ok != tc.found || row.pid != tc.pid || row.lastExit != tc.lastExit {
			t.Errorf("%s: got (%+v, %v), want pid=%d lastExit=%d found=%v", tc.label, row, ok, tc.pid, tc.lastExit, tc.found)
		}
	}
}

func TestFormatStatus_ReinstallHintOnlyForSpawnFailure(t *testing.T) {
	base := Status{Profile: "work", Installed: true, Loaded: true}
	reinstall := "teamscli auth daemon stop --profile work && teamscli auth daemon start --profile work"

	spawn := base
	spawn.LastExit = exConfig
	if out := FormatStatus(spawn); !strings.Contains(out, reinstall) {
		t.Errorf("exit 78 should suggest reinstall:\n%s", out)
	}

	failed := base
	failed.LastExit = 1
	out := FormatStatus(failed)
	if strings.Contains(out, reinstall) || !strings.Contains(out, "last run failed (exit 1)") {
		t.Errorf("exit 1 should show the failure without reinstall:\n%s", out)
	}
}

func TestPlist_CertIssuerIsForwardedEscaped(t *testing.T) {
	data := plistData{Label: Label("work"), Binary: "/usr/local/bin/teamscli", Profile: "work", Path: "/usr/bin",
		CertIssuer: "Contoso R&D <CA>", CertIssuerEnv: "TEAMSCLI_CERT_ISSUER"}
	var buf strings.Builder
	if err := plistTemplate.Execute(&buf, data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "<key>TEAMSCLI_CERT_ISSUER</key>\n\t\t<string>Contoso R&amp;D &lt;CA&gt;</string>") {
		t.Errorf("plist:\n%s", buf.String())
	}

	data.CertIssuer = ""
	buf.Reset()
	if err := plistTemplate.Execute(&buf, data); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "TEAMSCLI_CERT_ISSUER") {
		t.Errorf("unset issuer must not be written:\n%s", buf.String())
	}
}

func TestGetStatus_BinaryMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := "teamscli-test-missing-binary"
	missing := filepath.Join(home, "gone", "teamscli")

	data := plistData{Label: Label(profile), Binary: missing, Profile: profile, Interval: intervalSeconds, LogFile: LogPath(profile), Path: "/usr/bin"}
	var buf strings.Builder
	if err := plistTemplate.Execute(&buf, data); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(PlistPath(profile)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PlistPath(profile), []byte(buf.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	s := GetStatus(profile)
	if !s.Installed || !s.BinaryMissing || s.Binary != missing {
		t.Fatalf("got %+v, want installed with missing binary %s", s, missing)
	}
	if out := FormatStatus(s); !strings.Contains(out, "broken — binary not found: "+missing) {
		t.Errorf("FormatStatus:\n%s", out)
	}
}
