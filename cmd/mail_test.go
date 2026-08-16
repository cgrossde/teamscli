package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// runMailCmd runs the mail command subtree in isolation.
// It does NOT call buildRoot (which is in package main); instead it constructs
// the mail command tree directly.  This stays within the cmd package boundary.
func runMailCmd(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	root := &cobra.Command{Use: "teamscli", SilenceUsage: true, SilenceErrors: true}
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.AddCommand(NewMailCmd())
	root.SetArgs(append([]string{"mail"}, args...))
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

// ---------------------------------------------------------------------------
// mail (no subcommand) → help
// ---------------------------------------------------------------------------

func TestMailNoArgs_PrintsHelp(t *testing.T) {
	out, _, _ := runMailCmd(t)
	if !strings.Contains(out, "list") || !strings.Contains(out, "sent") ||
		!strings.Contains(out, "show") || !strings.Contains(out, "thread") ||
		!strings.Contains(out, "search") {
		t.Errorf("expected help with subcommands listed; got:\n%s", out)
	}
}

// ---------------------------------------------------------------------------
// mail show — argument parsing errors
// ---------------------------------------------------------------------------

func TestMailShow_NoRef(t *testing.T) {
	_, _, err := runMailCmd(t, "show")
	if err == nil {
		t.Fatal("expected error when no ref provided to mail show")
	}
}

func TestMailShow_WrongRefKind_ChatRef(t *testing.T) {
	// A chat: ref has valid syntax but will fail at ref kind check inside RunE,
	// BEFORE any keychain or network call, because ParseRef succeeds but returns
	// RefChat != RefMail.  The chat ID is long enough to bypass IsShortID.
	_, _, err := runMailCmd(t, "show", "chat:19:abcthread@thread.v2")
	// The call will reach keychain.ResolveDefault() because profile is empty.
	// That is acceptable: it fails fast with "no profile" before hitting the network.
	// Either "wrong ref kind" or "no profile" is a valid failure here.
	if err == nil {
		t.Fatal("expected error for wrong ref kind or missing profile in mail show")
	}
}

func TestMailShow_UnrecognisedRef(t *testing.T) {
	_, _, err := runMailCmd(t, "show", "bogus:1234")
	if err == nil {
		t.Fatal("expected error for unrecognised ref prefix in mail show")
	}
}

// ---------------------------------------------------------------------------
// mail thread — argument parsing errors
// ---------------------------------------------------------------------------

func TestMailThread_NoRef(t *testing.T) {
	_, _, err := runMailCmd(t, "thread")
	if err == nil {
		t.Fatal("expected error when no ref provided to mail thread")
	}
}

func TestMailThread_WrongRefKind(t *testing.T) {
	_, _, err := runMailCmd(t, "thread", "chat:19:abcthread@thread.v2")
	if err == nil {
		t.Fatal("expected error for wrong ref kind in mail thread")
	}
}

func TestMailThread_InvalidRef(t *testing.T) {
	_, _, err := runMailCmd(t, "thread", "bogus:1234")
	if err == nil {
		t.Fatal("expected error for invalid ref in mail thread")
	}
}

// ---------------------------------------------------------------------------
// mail search — argument parsing errors
// ---------------------------------------------------------------------------

func TestMailSearch_NoKeywords(t *testing.T) {
	_, _, err := runMailCmd(t, "search")
	if err == nil {
		t.Fatal("expected error when no keywords provided to mail search")
	}
}

// ---------------------------------------------------------------------------
// mail attachment — stub returns not-implemented
// ---------------------------------------------------------------------------

func TestMailAttachment_NotImplemented(t *testing.T) {
	_, _, err := runMailCmd(t, "attachment", "mail:a1b2c3d4")
	if err == nil {
		t.Fatal("expected not-implemented error for mail attachment")
	}
	if !strings.Contains(err.Error(), "not implemented") {
		t.Errorf("expected 'not implemented' in error; got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// mail list — flag parsing (fires before keychain call)
// ---------------------------------------------------------------------------

func TestMailList_InvalidSince(t *testing.T) {
	_, _, err := runMailCmd(t, "list", "--since", "not-a-date")
	if err == nil {
		t.Fatal("expected error for invalid --since value")
	}
}

func TestMailList_InvalidBefore(t *testing.T) {
	_, _, err := runMailCmd(t, "list", "--before", "not-a-date")
	if err == nil {
		t.Fatal("expected error for invalid --before value")
	}
}

// ---------------------------------------------------------------------------
// mail sent — flag parsing (fires before keychain call)
// ---------------------------------------------------------------------------

func TestMailSent_InvalidSince(t *testing.T) {
	_, _, err := runMailCmd(t, "sent", "--since", "not-a-date")
	if err == nil {
		t.Fatal("expected error for invalid --since value")
	}
}

func TestMailSent_InvalidBefore(t *testing.T) {
	_, _, err := runMailCmd(t, "sent", "--before", "not-a-date")
	if err == nil {
		t.Fatal("expected error for invalid --before value")
	}
}

// ---------------------------------------------------------------------------
// mail move — argument / flag parsing errors (fires before keychain call)
// ---------------------------------------------------------------------------

func TestMailMove_NoRef(t *testing.T) {
	_, _, err := runMailCmd(t, "move")
	if err == nil {
		t.Fatal("expected error when no ref is given")
	}
}

func TestMailMove_NoTo(t *testing.T) {
	// mail:bcb24efb is a well-formed ref; --to is missing → must fail before keychain.
	_, _, err := runMailCmd(t, "move", "mail:bcb24efb")
	if err == nil {
		t.Fatal("expected error when --to is missing")
	}
	if !strings.Contains(err.Error(), "--to is required") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestMailMove_WrongRefKind(t *testing.T) {
	// Long-form thread ID parses successfully as RefChat (bypasses short-ID cache lookup)
	// but fails the kind check inside RunE, before any keychain call.
	_, _, err := runMailCmd(t, "move", "chat:19:abcthread@thread.v2", "--to", "archive")
	if err == nil {
		t.Fatal("expected error for non-mail ref kind")
	}
}

func TestMailMove_InvalidRef(t *testing.T) {
	_, _, err := runMailCmd(t, "move", "notaref", "--to", "archive")
	if err == nil {
		t.Fatal("expected error for unrecognised ref")
	}
}
