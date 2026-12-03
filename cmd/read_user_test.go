package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/planea"
)

// Canonical placeholder set — no real tenant data appears anywhere in this file.
var (
	testUser = graph.User{
		ID:                "11112222-3333-4444-5555-666677778888",
		DisplayName:       "Alice Smith",
		UserPrincipalName: "alice.smith@contoso.com",
		Mail:              "alice.smith@contoso.com",
		JobTitle:          "Example Title",
	}

	testProf = planea.ShortProfile{
		UserPrincipalName: "alice.smith@contoso.com",
		Email:             "alice.smith@contoso.com",
		DisplayName:       "Alice Smith",
		GivenName:         "Alice",
		Surname:           "Smith",
		JobTitle:          "Example Title",
		Department:        "Example Department",
		UserLocation:      "BLDG, ROOM",
		CompanyName:       "Contoso",
		MRI:               "8:orgid:00000000-0000-0000-0000-000000000001",
		ObjectID:          "11112222-3333-4444-5555-666677778888",
	}

	// Every person is distinct, so each assertion identifies one entry.
	testOrg = []planea.OrgChartEntry{
		// Direct reports (ManagerLevel == 0) — sorted first by FetchOrgChart.
		{
			DisplayName:       "Carol Chen",
			UserPrincipalName: "carol.chen@contoso.com",
			Email:             "carol.chen@contoso.com",
			JobTitle:          "Example Title",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-000000000003",
			ObjectID:          "00000000-0000-0000-0000-000000000003",
			ManagerLevel:      0,
		},
		{
			DisplayName:       "Bob Jones",
			UserPrincipalName: "bob.jones@contoso.com",
			Email:             "bob.jones@contoso.com",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-000000000002",
			ObjectID:          "00000000-0000-0000-0000-000000000002",
			ManagerLevel:      0,
		},
		// Manager chain (level >= 1).
		{
			DisplayName:       "Dave Brown",
			UserPrincipalName: "dave.brown@contoso.com",
			Email:             "dave.brown@contoso.com",
			JobTitle:          "Example Title",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-000000000004",
			ObjectID:          "00000000-0000-0000-0000-000000000004",
			ManagerLevel:      1,
		},
		{
			DisplayName:       "Erin Davis",
			UserPrincipalName: "erin.davis@contoso.com",
			Email:             "erin.davis@contoso.com",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-000000000005",
			ObjectID:          "00000000-0000-0000-0000-000000000005",
			ManagerLevel:      2,
		},
		{
			DisplayName:       "Frank Wilson",
			UserPrincipalName: "frank.wilson@contoso.com",
			Email:             "frank.wilson@contoso.com",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-000000000006",
			ObjectID:          "00000000-0000-0000-0000-000000000006",
			ManagerLevel:      3,
		},
	}
)

func TestRenderUserText_FullProfile(t *testing.T) {
	var buf bytes.Buffer
	renderUserText(&buf, testUser, testProf, testOrg, false)
	out := buf.String()

	// Basic profile fields must be present.
	mustContain(t, out, "Name:        Alice Smith")
	mustContain(t, out, "UPN:         alice.smith@contoso.com")
	mustContain(t, out, "Department:  Example Department")
	mustContain(t, out, "Office:      BLDG, ROOM")
	mustContain(t, out, "Company:     Contoso")
	mustContain(t, out, "MRI:         8:orgid:00000000-0000-0000-0000-000000000001")

	// Manager chain header and entries.
	// testOrg has levels 1, 2, 3 → maxLevel=3 → dist: 1→L2, 2→L1, 3→Board.
	mustContain(t, out, "Manager chain (closest first):")
	mustHaveLine(t, out, "Board:", "frank.wilson@contoso.com")
	mustHaveLine(t, out, "L1:", "erin.davis@contoso.com")
	mustHaveLine(t, out, "L2:", "dave.brown@contoso.com")

	// Direct reports section.
	reports := out[strings.Index(out, "Direct reports (2):"):]
	mustContain(t, reports, "Carol Chen")
	mustContain(t, reports, "carol.chen@contoso.com")
	mustContain(t, reports, "Bob Jones")
	mustContain(t, reports, "bob.jones@contoso.com")
	mustNotContain(t, reports, "dave.brown@contoso.com")

	// Every org row drills down to that person, never to the subject.
	mustHaveLine(t, out, "L2:", "→ teamscli read user:"+idcache.ShortID("00000000-0000-0000-0000-000000000004"))
	mustHaveLine(t, out, "Board:", "→ teamscli read user:"+idcache.ShortID("00000000-0000-0000-0000-000000000006"))
	mustHaveLine(t, reports, "Carol Chen", "→ teamscli read user:"+idcache.ShortID("00000000-0000-0000-0000-000000000003"))
	mustNotContain(t, out, "read user:"+idcache.ShortID(testUser.ID))
}

func TestRenderUserText_NoOrgChart(t *testing.T) {
	var buf bytes.Buffer
	renderUserText(&buf, testUser, testProf, nil, false)
	out := buf.String()

	// Profile fields still present.
	mustContain(t, out, "Department:  Example Department")
	mustContain(t, out, "Office:      BLDG, ROOM")

	// Org sections must be absent.
	mustNotContain(t, out, "Manager chain")
	mustNotContain(t, out, "Direct reports")
}

func TestRenderUserJSON_FullProfile(t *testing.T) {
	var buf bytes.Buffer
	if err := renderUserJSON(&buf, testUser, testProf, testOrg); err != nil {
		t.Fatalf("renderUserJSON: %v", err)
	}

	// Decode as a generic map to validate structure without ordering constraints.
	var m map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("decode JSON: %v\noutput: %s", err, buf.String())
	}

	// Original six keys must be present.
	for _, key := range []string{"id", "short_id", "displayName", "userPrincipalName", "mail", "jobTitle"} {
		if _, ok := m[key]; !ok {
			t.Errorf("missing key %q", key)
		}
	}

	// short_id must have the correct kinded form.
	var shortID string
	if err := json.Unmarshal(m["short_id"], &shortID); err != nil {
		t.Fatalf("short_id: %v", err)
	}
	want := idcache.KindedShortID(idcache.KindUser, testUser.ID)
	if shortID != want {
		t.Errorf("short_id = %q, want %q", shortID, want)
	}

	// Plane A scalars.
	assertStringKey(t, m, "department", "Example Department")
	assertStringKey(t, m, "officeLocation", "BLDG, ROOM")
	assertStringKey(t, m, "companyName", "Contoso")

	// manager_chain: at least manager_chain[0].level == 1, [1].level == 2.
	var chain []map[string]json.RawMessage
	if err := json.Unmarshal(m["manager_chain"], &chain); err != nil {
		t.Fatalf("decode manager_chain: %v", err)
	}
	if len(chain) < 2 {
		t.Fatalf("manager_chain len = %d, want >= 2", len(chain))
	}
	assertIntKey(t, chain[0], "level", 1)
	assertIntKey(t, chain[1], "level", 2)

	// direct_reports length must match testOrg entries with ManagerLevel == 0.
	var reports []map[string]json.RawMessage
	if err := json.Unmarshal(m["direct_reports"], &reports); err != nil {
		t.Fatalf("decode direct_reports: %v", err)
	}
	wantReports := 0
	for _, e := range testOrg {
		if e.ManagerLevel == 0 {
			wantReports++
		}
	}
	if len(reports) != wantReports {
		t.Errorf("direct_reports len = %d, want %d", len(reports), wantReports)
	}

	// Empty-omission rule: when prof.Department is empty, the key must be absent.
	var buf2 bytes.Buffer
	emptyProf := planea.ShortProfile{} // all fields empty
	if err := renderUserJSON(&buf2, testUser, emptyProf, testOrg); err != nil {
		t.Fatalf("renderUserJSON (empty prof): %v", err)
	}
	var m2 map[string]json.RawMessage
	if err := json.Unmarshal(buf2.Bytes(), &m2); err != nil {
		t.Fatalf("decode JSON (empty prof): %v\noutput: %s", err, buf2.String())
	}
	if _, ok := m2["department"]; ok {
		t.Error("key 'department' present when prof.Department is empty; want absent")
	}
}

// ---------------------------------------------------------------------------
// test helpers
// ---------------------------------------------------------------------------

func mustContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Errorf("output missing %q\n\nfull output:\n%s", needle, haystack)
	}
}

// mustHaveLine asserts that one output line starts with prefix (after
// indentation) and contains want.
func mustHaveLine(t *testing.T, out, prefix, want string) {
	t.Helper()
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) && strings.Contains(line, want) {
			return
		}
	}
	t.Errorf("no line starting with %q contains %q\n\nfull output:\n%s", prefix, want, out)
}

func mustNotContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if strings.Contains(haystack, needle) {
		t.Errorf("output should not contain %q\n\nfull output:\n%s", needle, haystack)
	}
}

func assertStringKey(t *testing.T, m map[string]json.RawMessage, key, want string) {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		t.Errorf("missing key %q", key)
		return
	}
	var got string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Errorf("key %q: %v", key, err)
		return
	}
	if got != want {
		t.Errorf("key %q = %q, want %q", key, got, want)
	}
}

func assertIntKey(t *testing.T, m map[string]json.RawMessage, key string, want int) {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		t.Errorf("missing key %q", key)
		return
	}
	var got float64 // JSON numbers decode as float64 into interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Errorf("key %q: %v", key, err)
		return
	}
	if int(got) != want {
		t.Errorf("key %q = %d, want %d", key, int(got), want)
	}
}
