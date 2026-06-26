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
		ID:                "00000000-0000-0000-0000-00000000aaaa",
		DisplayName:       "Doe, Jane",
		UserPrincipalName: "jane.doe@example.com",
		Mail:              "jane.doe@example.com",
		JobTitle:          "Example Title",
	}

	testProf = planea.ShortProfile{
		UserPrincipalName: "jane.doe@example.com",
		Email:             "jane.doe@example.com",
		DisplayName:       "Doe, Jane",
		GivenName:         "Jane",
		Surname:           "Doe",
		JobTitle:          "Example Title",
		Department:        "Example Department",
		UserLocation:      "BLDG, ROOM",
		CompanyName:       "Example Corp",
		MRI:               "8:orgid:00000000-0000-0000-0000-00000000aaaa",
		ObjectID:          "00000000-0000-0000-0000-00000000aaaa",
	}

	testOrg = []planea.OrgChartEntry{
		// Direct reports (ManagerLevel == 0) — sorted first by FetchOrgChart.
		{
			DisplayName:       "Lin, Alex",
			UserPrincipalName: "alex.lin@example.com",
			Email:             "alex.lin@example.com",
			JobTitle:          "Example Title",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-00000000cccc",
			ObjectID:          "00000000-0000-0000-0000-00000000cccc",
			ManagerLevel:      0,
		},
		{
			DisplayName:       "Kim, Sam",
			UserPrincipalName: "sam.kim@example.com",
			Email:             "sam.kim@example.com",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-00000000dddd",
			ObjectID:          "00000000-0000-0000-0000-00000000dddd",
			ManagerLevel:      0,
		},
		// Manager chain (level >= 1).
		{
			DisplayName:       "Roe, Richard",
			UserPrincipalName: "richard.roe@example.com",
			Email:             "richard.roe@example.com",
			JobTitle:          "Example Title",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-00000000bbbb",
			ObjectID:          "00000000-0000-0000-0000-00000000bbbb",
			ManagerLevel:      1,
		},
		{
			DisplayName:       "Roe, Richard Sr",
			UserPrincipalName: "richard.roe.sr@example.com",
			Email:             "richard.roe.sr@example.com",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-00000000eeee",
			ObjectID:          "00000000-0000-0000-0000-00000000eeee",
			ManagerLevel:      2,
		},
		{
			DisplayName:       "Roe, Richard II",
			UserPrincipalName: "richard.roe.ii@example.com",
			Email:             "richard.roe.ii@example.com",
			Department:        "Example Department",
			MRI:               "8:orgid:00000000-0000-0000-0000-00000000ffff",
			ObjectID:          "00000000-0000-0000-0000-00000000ffff",
			ManagerLevel:      3,
		},
	}
)

func TestRenderUserText_FullProfile(t *testing.T) {
	var buf bytes.Buffer
	renderUserText(&buf, testUser, testProf, testOrg, false, "")
	out := buf.String()

	// Basic profile fields must be present.
	mustContain(t, out, "Name:        Doe, Jane")
	mustContain(t, out, "UPN:         jane.doe@example.com")
	mustContain(t, out, "Department:  Example Department")
	mustContain(t, out, "Office:      BLDG, ROOM")
	mustContain(t, out, "Company:     Example Corp")
	mustContain(t, out, "MRI:         8:orgid:00000000-0000-0000-0000-00000000aaaa")

	// Manager chain header and entries.
	// testOrg has levels 1, 2, 3 → maxLevel=3 → dist: 1→L2, 2→L1, 3→Board.
	mustContain(t, out, "Manager chain (closest first):")
	mustContain(t, out, "Board:")
	mustContain(t, out, "richard.roe.ii@example.com") // level 3 = Board
	mustContain(t, out, "L1:")
	mustContain(t, out, "richard.roe.sr@example.com") // level 2 = L1
	mustContain(t, out, "L2:")
	mustContain(t, out, "richard.roe@example.com")    // level 1 = L2

	// Direct reports section.
	mustContain(t, out, "Direct reports (2):")
	mustContain(t, out, "alex.lin@example.com")
	mustContain(t, out, "sam.kim@example.com")

	// Drill-down hint (short ID form).
	mustContain(t, out, "→ teamscli read user:")
}

func TestRenderUserText_NoOrgChart(t *testing.T) {
	var buf bytes.Buffer
	renderUserText(&buf, testUser, testProf, nil, false, "")
	out := buf.String()

	// Profile fields still present.
	mustContain(t, out, "Department:  Example Department")
	mustContain(t, out, "Office:      BLDG, ROOM")

	// Org sections must be absent.
	mustNotContain(t, out, "Manager chain")
	mustNotContain(t, out, "Direct reports")

	// Drill-down hint still present.
	mustContain(t, out, "→ teamscli read user:")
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
	assertStringKey(t, m, "companyName", "Example Corp")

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
