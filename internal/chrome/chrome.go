// Package chrome holds the Chrome configuration shared by every teamscli
// launch on the teamscli Chrome profile: the visible login window
// (internal/graph) and headless chromedp sessions (internal/browser).
package chrome

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/cgrossde/teamscli/internal/filelock"
)

// AutoSelectCertificate is the switch that suppresses the client-certificate
// picker. It is repeated once per pattern in Switches.
const AutoSelectCertificate = "auto-select-certificate-for-urls"

// CertIssuerEnv names the environment variable holding the issuer CN of the
// corporate SSO client certificate (e.g. "Contoso Engineering SSO CA G2").
// It is tenant-specific, so it is configured rather than built in.
const CertIssuerEnv = "TEAMSCLI_CERT_ISSUER"

// certHosts are the AAD hosts that request the client certificate.
var certHosts = []string{
	"https://login.microsoftonline.com",
	"https://login.microsoft.com",
	"https://certauth.login.microsoftonline.com",
}

// certSwitches returns one auto-select switch per AAD host for the issuer CN
// in CertIssuerEnv, or none when it is unset.
func certSwitches() []Switch {
	cn := os.Getenv(CertIssuerEnv)
	if cn == "" {
		return nil
	}
	type issuer struct {
		CN string `json:"CN"`
	}
	type filter struct {
		Issuer issuer `json:"ISSUER"`
	}
	type rule struct {
		Pattern string `json:"pattern"`
		Filter  filter `json:"filter"`
	}
	out := make([]Switch, 0, len(certHosts))
	for _, host := range certHosts {
		v, _ := json.Marshal(rule{Pattern: host, Filter: filter{Issuer: issuer{CN: cn}}})
		out = append(out, Switch{Name: AutoSelectCertificate, Value: string(v)})
	}
	return out
}

// Switch is one Chrome command-line switch. An empty Value is a boolean switch.
type Switch struct {
	Name  string
	Value string
}

// Arg renders s as a command-line argument.
func (s Switch) Arg() string {
	if s.Value == "" {
		return "--" + s.Name
	}
	return "--" + s.Name + "=" + s.Value
}

// Switches returns the switches every teamscli Chrome launch uses.
//
// Chrome must use the real login keychain, which holds the corporate client
// certificate and the "Chrome Safe Storage" key that encrypts cookies.
func Switches() []Switch {
	return append(certSwitches(), []Switch{
		{Name: "use-mock-keychain", Value: "false"},
		{Name: "disable-component-update"},
		{Name: "disable-background-networking"},
		{Name: "no-first-run"},
		{Name: "no-default-browser-check"},
		{Name: "disable-sync"},
		{Name: "deny-permission-prompts"},
		{Name: "disable-features", Value: "Translate"},
	}...)
}

// ProfileDir is the Chrome user-data directory shared by all teamscli
// profiles; it holds the AAD SSO cookies.
func ProfileDir() string {
	return filepath.Join(os.Getenv("HOME"), ".config", "teamscli", "chrome-profile")
}

// Lock takes the global Chrome lock. Anything that launches or kills Chrome on
// ProfileDir must hold it: Chrome allows one instance per profile directory,
// and the login flow kills every process on it. onWait, when non-nil, is
// called once if another process holds the lock.
//
// Lock order is Chrome → keychain: never call Lock while holding
// keychain.WithLock.
func Lock(ctx context.Context, onWait func()) (unlock func(), err error) {
	path := filepath.Join(os.Getenv("HOME"), ".config", "teamscli", "chrome-profile.lock")
	unlock, err = filelock.Lock(ctx, path, onWait)
	if err != nil {
		return nil, fmt.Errorf("Chrome profile lock: %w", err)
	}
	return unlock, nil
}

// FindBinary returns the path to the first Chrome/Chromium/Brave binary
// found, or an error if none are present.
// CHROME_APP env var (path to the .app bundle or binary) overrides the search.
func FindBinary() (string, error) {
	if p := os.Getenv("CHROME_APP"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/usr/bin/google-chrome",
		"/usr/bin/google-chrome-stable",
		"/usr/bin/chromium-browser",
		"/usr/bin/chromium",
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium-browser", "chromium"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no Chrome, Chromium, or Brave browser found; install Google Chrome or set CHROME_APP")
}
