package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveDownloadPath_DefaultUsesNameInCWD(t *testing.T) {
	dir := t.TempDir()
	cd(t, dir)

	got, err := resolveDownloadPath("", "report.pdf", "blob-abcd1234", ".pdf")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "report.pdf" {
		t.Errorf("default destination should be the bare filename in CWD; got %q", got)
	}
}

func TestResolveDownloadPath_FallbackBaseWhenNameEmpty(t *testing.T) {
	dir := t.TempDir()
	cd(t, dir)

	got, err := resolveDownloadPath("", "", "blob-abcd1234", ".bin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "blob-abcd1234.bin" {
		t.Errorf("expected fallback base+ext, got %q", got)
	}
}

func TestResolveDownloadPath_OutAsDirectory_AppendsName(t *testing.T) {
	dir := t.TempDir()
	got, err := resolveDownloadPath(dir, "report.pdf", "blob-x", ".pdf")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != filepath.Join(dir, "report.pdf") {
		t.Errorf("expected dir + name, got %q", got)
	}
}

func TestResolveDownloadPath_OutAsFile_LiteralPath(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "custom.pdf")
	got, err := resolveDownloadPath(dest, "report.pdf", "blob-x", ".pdf")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != dest {
		t.Errorf("expected literal --out path, got %q", got)
	}
}

func TestResolveDownloadPath_RefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(dest, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := resolveDownloadPath(dest, "report.pdf", "blob-x", ".pdf")
	if err == nil {
		t.Fatal("expected error when destination exists")
	}
	if !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Errorf("error message should explain overwrite policy; got %q", err.Error())
	}
}

func TestResolveDownloadPath_StripsPathSeparatorsFromName(t *testing.T) {
	// A malicious / corrupted blob name like "../etc/passwd" must not escape
	// the destination directory.
	dir := t.TempDir()
	cd(t, dir)

	got, err := resolveDownloadPath("", "../escape.txt", "blob-x", ".txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "escape.txt" {
		t.Errorf("expected sanitised filename in CWD, got %q", got)
	}
}

// cd switches into dir for the duration of the test, restoring the prior CWD.
func cd(t *testing.T, dir string) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(prev)
	})
}
