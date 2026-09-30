package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func runMeetingsCmd(t *testing.T, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "teamscli", SilenceUsage: true, SilenceErrors: true}
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.AddCommand(NewMeetingsCmd())
	root.SetArgs(append([]string{"meetings"}, args...))
	return root.Execute()
}

func TestMeetingsTranscriptRequiresOneRecordingSelector(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		err := runMeetingsCmd(t, "transcript")
		if err == nil || !strings.Contains(err.Error(), "chat ref or --recording-url") {
			t.Fatalf("expected missing selector error, got %v", err)
		}
	})

	t.Run("conflicting", func(t *testing.T) {
		err := runMeetingsCmd(t, "transcript", "chat:19:abc123@thread.v2", "--recording-url", "https://contoso-my.sharepoint.com/:v:/p/alice_smith/example")
		if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
			t.Fatalf("expected conflicting selector error, got %v", err)
		}
	})
}

func TestMeetingsTranscriptRejectsNonSharePointRecordingURL(t *testing.T) {
	err := runMeetingsCmd(t, "transcript", "--recording-url", "https://example.com/recording.mp4")
	if err == nil || !strings.Contains(err.Error(), "sharepoint.com host") {
		t.Fatalf("expected SharePoint host error, got %v", err)
	}
}

func TestValidateSharePointRecordingURL(t *testing.T) {
	for _, raw := range []string{
		"https://contoso.sharepoint.com/sites/engineering/recording.mp4",
		"https://contoso-my.sharepoint.com/:v:/p/alice_smith/example",
	} {
		if err := validateSharePointRecordingURL(raw); err != nil {
			t.Errorf("validateSharePointRecordingURL(%q): %v", raw, err)
		}
	}
}
