package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
)

// openRefURL is a test helper that calls openRef with printOnly=true and
// returns the first non-note line of output (the URL).
func openRefURL(t *testing.T, r graph.Ref) string {
	t.Helper()
	var sb strings.Builder
	err := openRef(context.Background(), &sb, r, "" /*profile*/, nil /*cache*/, true /*printOnly*/)
	if err != nil {
		t.Fatalf("openRef: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(sb.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("openRef produced no output")
	}
	return lines[0]
}

// -------------------------------------------------------------------------
// Chat
// -------------------------------------------------------------------------

func TestOpen_Chat(t *testing.T) {
	r := graph.Ref{Kind: graph.RefChat, ChatID: "19:abc123@unq.gbl.spaces"}
	got := openRefURL(t, r)
	// url.PathEscape preserves : and @ as valid path-segment characters.
	// Teams routes correctly on the unencoded form (confirmed via live testing).
	if !strings.Contains(got, "/l/chat/") {
		t.Errorf("expected /l/chat/ in URL, got: %s", got)
	}
	if !strings.Contains(got, "19:abc123@unq.gbl.spaces") && !strings.Contains(got, "19%3Aabc123%40unq.gbl.spaces") {
		t.Errorf("expected chat ID in URL, got: %s", got)
	}
	if !strings.HasSuffix(strings.TrimRight(got, "/"), "/conversations") {
		t.Errorf("expected /conversations suffix, got: %s", got)
	}
}

func TestOpen_ChatMessage(t *testing.T) {
	r := graph.Ref{Kind: graph.RefChatMessage, ChatID: "19:abc@unq.gbl.spaces", MessageID: "1234567890"}
	got := openRefURL(t, r)
	if !strings.Contains(got, "/l/message/") {
		t.Errorf("expected /l/message/ in URL, got: %s", got)
	}
	if !strings.Contains(got, "1234567890") {
		t.Errorf("expected messageId in URL, got: %s", got)
	}
	if !strings.Contains(got, "contextType") {
		t.Errorf("expected context param in URL, got: %s", got)
	}
}

func TestOpen_ChatMeetingThread(t *testing.T) {
	r := graph.Ref{Kind: graph.RefChat, ChatID: "19:meeting_abc123@thread.v2"}
	got := openRefURL(t, r)
	if !strings.Contains(got, "/l/chat/") {
		t.Errorf("expected /l/chat/ in URL, got: %s", got)
	}
	if !strings.Contains(got, "19:meeting_abc123@thread.v2") && !strings.Contains(got, "19%3Ameeting_abc123%40thread.v2") {
		t.Errorf("expected chat ID in URL, got: %s", got)
	}
}

// -------------------------------------------------------------------------
// User
// -------------------------------------------------------------------------

func TestOpen_User(t *testing.T) {
	r := graph.Ref{Kind: graph.RefUser, UserID: "jane.doe@contoso.com"}
	got := openRefURL(t, r)
	want := "https://teams.microsoft.com/l/chat/0/0?users=jane.doe%40contoso.com"
	if got != want {
		t.Errorf("user URL\n got:  %s\nwant: %s", got, want)
	}
}

// -------------------------------------------------------------------------
// Channel (no cache — tenantID call will fail without a profile/Plane A)
// -------------------------------------------------------------------------

func TestOpen_Channel_NeedsTenant(t *testing.T) {
	r := graph.Ref{Kind: graph.RefChannel, TeamID: "team-guid", ChannelID: "19:ch@thread.tacv2"}
	var sb strings.Builder
	err := openRef(context.Background(), &sb, r, "" /*profile*/, nil /*cache*/, true)
	// Expected: fails because tenantID requires a Plane A snapshot (no profile).
	if err == nil {
		t.Fatalf("expected error for channel ref with no profile, got URL: %s", sb.String())
	}
	if !strings.Contains(err.Error(), "tenant") {
		t.Errorf("expected tenant-related error, got: %v", err)
	}
}

// -------------------------------------------------------------------------
// Outlook mail — no navigation, prints OWA URL + note
// -------------------------------------------------------------------------

func TestOpen_Mail_PrintsOWAURL(t *testing.T) {
	// Use a realistic (but fake) Exchange item ID — standard base64 chars.
	nativeID := "AQMkADUxMjEwNWQxLWU0N2ItNDcxNS1iZTBk"
	r := graph.Ref{Kind: graph.RefMail, MailID: nativeID}
	var sb strings.Builder
	err := openRef(context.Background(), &sb, r, "" /*profile*/, nil /*cache*/, true /*printOnly*/)
	if err != nil {
		t.Fatalf("openRef mail: %v", err)
	}
	out := sb.String()
	if !strings.Contains(out, "outlook.office365.com") {
		t.Errorf("expected OWA URL in output, got: %s", out)
	}
	if !strings.Contains(out, "ItemID=") {
		t.Errorf("expected ItemID param in OWA URL, got: %s", out)
	}
	if !strings.Contains(out, "note:") {
		t.Errorf("expected note about macOS limitation, got: %s", out)
	}
}

func TestOpen_MailThread_PrintsOWAURL(t *testing.T) {
	r := graph.Ref{Kind: graph.RefMailThread, ThreadID: "AQMkConversationID"}
	var sb strings.Builder
	err := openRef(context.Background(), &sb, r, "", nil, true)
	if err != nil {
		t.Fatalf("openRef thread: %v", err)
	}
	if !strings.Contains(sb.String(), "outlook.office365.com") {
		t.Errorf("expected OWA URL, got: %s", sb.String())
	}
}

// -------------------------------------------------------------------------
// buildOWAMessageURL — ID conversion
// -------------------------------------------------------------------------

func TestBuildOWAMessageURL(t *testing.T) {
	// Graph uses URL-safe base64 (_/-); OWA needs standard base64 (+/=).
	// Input has _ and - which should be converted.
	id := "AQMkADUx_abc-def=="
	got := buildOWAMessageURL(id)
	// _ → /, - → +
	if strings.Contains(got, "_") {
		t.Errorf("URL-safe _ should be converted to /, got: %s", got)
	}
	if strings.Contains(got, "-") && strings.Contains(got, "ItemID") {
		// Only check the ItemID portion — the base URL has no dashes
		itemStart := strings.Index(got, "ItemID=")
		if itemStart >= 0 && strings.Contains(got[itemStart:], "-") {
			t.Errorf("URL-safe - should be converted to +, got: %s", got)
		}
	}
	if !strings.Contains(got, "viewmodel=ReadMessageItem") {
		t.Errorf("expected OWA viewmodel param, got: %s", got)
	}
}

// -------------------------------------------------------------------------
// launch — non-macOS returns error
// -------------------------------------------------------------------------

func TestLaunch_NonMacOS(t *testing.T) {
	if isRunningOnDarwin() {
		t.Skip("skipping non-darwin test on darwin")
	}
	err := launchForTest("com.microsoft.teams2", "https://example.com")
	if err == nil {
		t.Fatal("expected error on non-macOS")
	}
	if !strings.Contains(err.Error(), "macOS") {
		t.Errorf("expected macOS error message, got: %v", err)
	}
}

// -------------------------------------------------------------------------
// Flag parsing — no ref arg
// -------------------------------------------------------------------------

func TestOpen_NoArgs(t *testing.T) {
	cmd := NewOpenCmd()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error with no args")
	}
}

// -------------------------------------------------------------------------
// --url flag: unknown profile still works (printOnly skips app launch)
// -------------------------------------------------------------------------

func TestOpen_URLFlag_NoKeychain(t *testing.T) {
	// chat ref is resolvable without a cache (native ID, no short ID lookup).
	r := graph.Ref{Kind: graph.RefChat, ChatID: "19:abc@unq.gbl.spaces"}
	var sb strings.Builder
	// printOnly=true: never reaches keychain or open(1)
	err := openRef(context.Background(), &sb, r, "nonexistent-profile", nil, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(sb.String(), "teams.microsoft.com") {
		t.Errorf("expected Teams URL, got: %s", sb.String())
	}
}

// -------------------------------------------------------------------------
// idcache channel name lookup
// -------------------------------------------------------------------------

func TestChannelURL_FallbackName(t *testing.T) {
	// Without a cache, channelName falls back to "channel".
	u, err := channelURL("team-guid", "19:ch@thread.tacv2", "", "testprofile", nil)
	// Will fail on tenantID (no Plane A snapshot for "testprofile") — that's expected.
	// We only want to confirm it doesn't panic and the error is tenant-related.
	if err == nil {
		// If somehow succeeded (CI with a real snapshot), at least validate the URL.
		if !strings.Contains(u, "/l/channel/") {
			t.Errorf("expected /l/channel/ in URL, got: %s", u)
		}
		return
	}
	if !strings.Contains(err.Error(), "tenant") && !strings.Contains(err.Error(), "snapshot") && !strings.Contains(err.Error(), "Plane A") {
		t.Errorf("unexpected error: %v", err)
	}
}

// -------------------------------------------------------------------------
// Helpers shared with production code — exposed for testing
// -------------------------------------------------------------------------

// isRunningOnDarwin is a thin wrapper so tests can detect the OS.
func isRunningOnDarwin() bool {
	return isDarwin()
}

// launchForTest exposes launch for OS-gating tests.
func launchForTest(bundleID, u string) error {
	return launch(context.Background(), bundleID, u)
}

// Ensure idcache import is used (via KindedShortID in openRef's callers).
var _ = idcache.KindUser
