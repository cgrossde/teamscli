package chrome

import (
	"encoding/json"
	"testing"
)

func TestSwitches_CertIssuer(t *testing.T) {
	t.Setenv(CertIssuerEnv, "")
	for _, s := range Switches() {
		if s.Name == AutoSelectCertificate {
			t.Fatalf("unset issuer emitted %s", s.Arg())
		}
	}

	t.Setenv(CertIssuerEnv, `Contoso "Engineering" SSO CA`)
	var patterns []string
	for _, s := range Switches() {
		if s.Name != AutoSelectCertificate {
			continue
		}
		var rule struct {
			Pattern string `json:"pattern"`
			Filter  struct {
				Issuer struct {
					CN string `json:"CN"`
				} `json:"ISSUER"`
			} `json:"filter"`
		}
		if err := json.Unmarshal([]byte(s.Value), &rule); err != nil {
			t.Fatalf("%s: %v", s.Value, err)
		}
		if rule.Filter.Issuer.CN != `Contoso "Engineering" SSO CA` {
			t.Errorf("CN = %q", rule.Filter.Issuer.CN)
		}
		patterns = append(patterns, rule.Pattern)
	}
	if len(patterns) != len(certHosts) {
		t.Errorf("patterns = %v, want %v", patterns, certHosts)
	}
}
