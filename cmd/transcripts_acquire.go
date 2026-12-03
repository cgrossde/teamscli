package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

const (
	transcriptManifestName = ".transcript_manifest.json"
	maxAcquireDays         = 31
)

type acquireTranscriptsFlags struct {
	Profile string
	Since   string
	Before  string
	Out     string
	Format  string
	Force   bool
	DryRun  bool
	Limit   int
	JSON    bool
}

type transcriptManifest struct {
	Version    int                                `json:"version"`
	Downloaded map[string]transcriptManifestEntry `json:"downloaded"`
}

type transcriptManifestEntry struct {
	MeetingID       string `json:"meetingId"`
	TranscriptID    string `json:"transcriptId"`
	CreatedDateTime string `json:"createdDateTime"`
	Subject         string `json:"subject,omitempty"`
	RawFilename     string `json:"rawFilename,omitempty"`
	RawSHA256       string `json:"rawSha256,omitempty"`
	CleanedFilename string `json:"cleanedFilename,omitempty"`
	CleanedSHA256   string `json:"cleanedSha256,omitempty"`
}

func newMeetingAcquireTranscriptsCmd() *cobra.Command {
	var flags acquireTranscriptsFlags

	cmd := &cobra.Command{
		Use:   "acquire-transcripts",
		Short: "Download all meeting transcripts in a date range (Graph)",
		Long: `Download every available Teams meeting transcript in an inclusive UTC
date range, up to 31 days. For each day it reads /me/calendarView, resolves
online meetings, lists their transcripts, filters by createdDateTime, and
writes VTT and/or cleaned text files under --out.

Requires OnlineMeetings.Read and OnlineMeetingTranscript.Read.All in
TEAMSCLI_SCOPES. This command has no browser fallback: use
'teamscli meetings transcript chat:<chatId>' for meetings that are not
accessible through Graph.

Re-runs are idempotent. A .transcript_manifest.json file stores SHA-256 hashes;
unchanged transcripts are skipped, and corrupted or unmanifested files are
never silently overwritten.`,
		Example: `  teamscli meetings acquire-transcripts --since 2026-11-01 --before 2026-11-07 --out ~/meeting-transcripts
  teamscli meetings acquire-transcripts --since 2026-11-01 --before 2026-11-01 --out ./out --format txt
  teamscli meetings acquire-transcripts --since 2026-10-01 --before 2026-10-31 --out ./out --dry-run`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return runAcquireTranscripts(c, flags)
		},
	}

	cmd.Flags().StringVar(&flags.Profile, "profile", "", "credential profile")
	cmd.Flags().StringVar(&flags.Since, "since", "", "inclusive UTC start date (YYYY-MM-DD, today, 7d, …); required")
	cmd.Flags().StringVar(&flags.Before, "before", "", "inclusive UTC end date (YYYY-MM-DD, today, 7d, …); defaults to --since")
	cmd.Flags().StringVar(&flags.Out, "out", "", "output directory (required)")
	cmd.Flags().StringVar(&flags.Format, "format", "both", "output format: vtt, txt, or both")
	cmd.Flags().BoolVar(&flags.Force, "force", false, "re-download and overwrite existing manifest-tracked files")
	cmd.Flags().BoolVar(&flags.DryRun, "dry-run", false, "list what would be downloaded without writing files")
	cmd.Flags().IntVar(&flags.Limit, "limit", 100, "max calendar events to inspect per day")
	cmd.Flags().BoolVar(&flags.JSON, "json", false, "emit NDJSON outcome records")
	return cmd
}

func runAcquireTranscripts(c *cobra.Command, flags acquireTranscriptsFlags) error {
	profile := flags.Profile
	if profile == "" {
		var err error
		profile, err = keychain.ResolveDefault()
		if err != nil {
			return fmt.Errorf("no profile — run: teamscli auth login")
		}
	}

	start, end, err := acquireDateRange(flags.Since, flags.Before)
	if err != nil {
		return err
	}
	if flags.Out == "" {
		return fmt.Errorf("--out is required; transcripts are never written into an arbitrary working directory")
	}
	if flags.Format != "vtt" && flags.Format != "txt" && flags.Format != "both" {
		return fmt.Errorf("invalid --format %q; use vtt, txt, or both", flags.Format)
	}
	if flags.Limit <= 0 {
		flags.Limit = 100
	}

	client, err := graph.NewClient(profile)
	if err != nil {
		return fmt.Errorf("auth: %w; run: teamscli auth login", err)
	}
	if !client.HasScopes(scopeOnlineMeetingsRead, scopeTranscriptRead) {
		return fmt.Errorf(
			"acquire-transcripts requires Graph scopes %s %s — add them to TEAMSCLI_SCOPES and run: teamscli auth login",
			scopeOnlineMeetingsRead, scopeTranscriptRead,
		)
	}

	if !flags.DryRun {
		if err := os.MkdirAll(flags.Out, 0o700); err != nil {
			return fmt.Errorf("create output directory %s: %w", flags.Out, err)
		}
	}

	manifest, err := loadTranscriptManifest(flags.Out)
	if err != nil {
		return err
	}

	ctx := context.Background()
	out := c.OutOrStdout()
	errOut := c.ErrOrStderr()

	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		dayStart := day
		dayEnd := day.AddDate(0, 0, 1)
		dateText := day.Format("2006-01-02")

		events, err := graph.ListCalendarEvents(ctx, client, dayStart, dayEnd, flags.Limit)
		if err != nil {
			return fmt.Errorf("list calendar for %s: %w", dateText, err)
		}

		for _, event := range events {
			if !event.IsOnlineMeeting || event.IsCancelled {
				continue
			}
			if event.OnlineMeeting == nil || event.OnlineMeeting.JoinURL == "" {
				continue
			}

			meetingID, err := retryGraphCall(func() (string, error) {
				return graph.ResolveOnlineMeetingID(ctx, client, event.OnlineMeeting.JoinURL)
			})
			if err != nil {
				if isTenantTranscriptDisabled(err) || isAuthFailure(err) {
					return wrapTranscriptGraphError(err)
				}
				warnAcquire(out, errOut, flags.JSON, event.Subject, "resolve online meeting: "+err.Error())
				continue
			}

			transcripts, err := retryGraphCall(func() ([]graph.Transcript, error) {
				return graph.ListMeetingTranscripts(ctx, client, meetingID)
			})
			if err != nil {
				if errors.Is(err, graph.ErrNoTranscripts) {
					continue // normal: meeting was not transcribed
				}
				if isTenantTranscriptDisabled(err) || isAuthFailure(err) {
					return wrapTranscriptGraphError(err)
				}
				warnAcquire(out, errOut, flags.JSON, event.Subject, "list transcripts: "+err.Error())
				continue
			}

			for _, t := range transcripts {
				if !strings.HasPrefix(t.CreatedDateTime, dateText) {
					continue // record belongs to a different occurrence of a recurring meeting
				}
				if err := acquireOneTranscript(ctx, client, flags, manifest, event, meetingID, t, out, errOut); err != nil {
					if isTenantTranscriptDisabled(err) || isAuthFailure(err) {
						return err
					}
					warnAcquire(out, errOut, flags.JSON, event.Subject, "download transcript: "+err.Error())
				}
			}
		}
	}

	if !flags.DryRun {
		if err := saveTranscriptManifest(flags.Out, manifest); err != nil {
			return err
		}
	}
	return nil
}

func acquireDateRange(since, before string) (time.Time, time.Time, error) {
	if since == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("--since is required; use YYYY-MM-DD, today, or 7d")
	}
	startLocal, err := graph.ParseDateFlag(since)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("--since: %w", err)
	}
	start := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, time.UTC)

	endLocal := startLocal
	if before != "" {
		endLocal, err = graph.ParseDateFlag(before)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("--before: %w", err)
		}
	}
	end := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, time.UTC)

	if end.Before(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("--before must not be earlier than --since")
	}
	if int(end.Sub(start).Hours()/24)+1 > maxAcquireDays {
		return time.Time{}, time.Time{}, fmt.Errorf("date range exceeds the %d-day acquisition limit", maxAcquireDays)
	}
	return start, end, nil
}

func acquireOneTranscript(
	ctx context.Context,
	client *graph.Client,
	flags acquireTranscriptsFlags,
	manifest *transcriptManifest,
	event graph.CalendarEvent,
	meetingID string,
	t graph.Transcript,
	out, errOut io.Writer,
) error {
	key := meetingID + ":" + t.ID
	entry, seen := manifest.Downloaded[key]

	if seen && !flags.Force {
		ok, err := verifyTranscriptEntry(flags.Out, entry)
		if err != nil {
			return err
		}
		if ok {
			emitAcquireRecord(out, flags.JSON, map[string]any{
				"status":          "skipped",
				"meetingId":       meetingID,
				"transcriptId":    t.ID,
				"subject":         event.Subject,
				"createdDateTime": t.CreatedDateTime,
				"reason":          "already in manifest",
			}, fmt.Sprintf("[SKIP] %s  %s", event.Subject, t.ID))
			return nil
		}
		// A manifest entry whose files are missing is re-downloaded. A hash
		// mismatch is returned as an error by verifyTranscriptEntry.
	}

	if flags.DryRun {
		emitAcquireRecord(out, flags.JSON, map[string]any{
			"status":          "planned",
			"meetingId":       meetingID,
			"transcriptId":    t.ID,
			"subject":         event.Subject,
			"createdDateTime": t.CreatedDateTime,
		}, fmt.Sprintf("[PLAN] %s  %s  %s", t.CreatedDateTime, event.Subject, t.ID))
		return nil
	}

	vtt, err := retryGraphCall(func() ([]byte, error) {
		return graph.GetTranscriptVTT(ctx, client, meetingID, t.ID)
	})
	if err != nil {
		return err
	}

	base := transcriptArtifactBase(event.Subject, t.CreatedDateTime, t.ID)
	nowEntry := transcriptManifestEntry{
		MeetingID:       meetingID,
		TranscriptID:    t.ID,
		CreatedDateTime: t.CreatedDateTime,
		Subject:         event.Subject,
	}

	var rawName, cleanedName string

	if flags.Format == "vtt" || flags.Format == "both" {
		rawName = base + ".vtt"
		if err := writeAcquireFile(filepath.Join(flags.Out, rawName), vtt, flags.Force); err != nil {
			return err
		}
		sum, err := sha256File(filepath.Join(flags.Out, rawName))
		if err != nil {
			return err
		}
		nowEntry.RawFilename = rawName
		nowEntry.RawSHA256 = sum
	}

	if flags.Format == "txt" || flags.Format == "both" {
		cleanedName = base + ".txt"
		text := graph.ParseVTTToText(vtt)
		if err := writeAcquireFile(filepath.Join(flags.Out, cleanedName), []byte(text+"\n"), flags.Force); err != nil {
			// Do not leave an unmanifested .vtt behind: the next run would
			// refuse to overwrite it. With --force the file may have replaced
			// an older valid one, so leave it alone.
			if rawName != "" && !flags.Force {
				_ = os.Remove(filepath.Join(flags.Out, rawName))
			}
			return err
		}
		sum, err := sha256File(filepath.Join(flags.Out, cleanedName))
		if err != nil {
			return err
		}
		nowEntry.CleanedFilename = cleanedName
		nowEntry.CleanedSHA256 = sum
	}

	manifest.Downloaded[key] = nowEntry
	if err := saveTranscriptManifest(flags.Out, manifest); err != nil {
		return err
	}

	emitAcquireRecord(out, flags.JSON, map[string]any{
		"status":          "downloaded",
		"meetingId":       meetingID,
		"transcriptId":    t.ID,
		"subject":         event.Subject,
		"createdDateTime": t.CreatedDateTime,
		"vttFile":         rawName,
		"txtFile":         cleanedName,
	}, fmt.Sprintf("[OK] Downloaded %s", base))

	return nil
}

func transcriptArtifactBase(subject, createdDateTime, transcriptID string) string {
	dateText := createdDateTime
	if len(dateText) >= 10 {
		dateText = dateText[:10]
	} else {
		dateText = time.Now().UTC().Format("2006-01-02")
	}
	return dateText + "-" + transcriptSlug(subject) + "-" + idcache.ShortID(transcriptID)
}

// transcriptSlug converts a meeting subject into a filesystem-safe slug.
func transcriptSlug(subject string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(subject) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 60 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "meeting"
	}
	return slug
}

func writeAcquireFile(path string, data []byte, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE
	if !force {
		flags |= os.O_EXCL
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("refusing to overwrite unmanifested file %s; pass --force to replace it", path)
		}
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func loadTranscriptManifest(dir string) (*transcriptManifest, error) {
	path := filepath.Join(dir, transcriptManifestName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &transcriptManifest{
				Version:    1,
				Downloaded: make(map[string]transcriptManifestEntry),
			}, nil
		}
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}

	var manifest transcriptManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if manifest.Downloaded == nil {
		manifest.Downloaded = make(map[string]transcriptManifestEntry)
	}
	if manifest.Version == 0 {
		manifest.Version = 1
	}
	return &manifest, nil
}

func saveTranscriptManifest(dir string, manifest *transcriptManifest) error {
	path := filepath.Join(dir, transcriptManifestName)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".transcript_manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create manifest temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod manifest temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write manifest temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync manifest temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close manifest temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace manifest %s: %w", path, err)
	}
	return nil
}

func verifyTranscriptEntry(dir string, entry transcriptManifestEntry) (bool, error) {
	check := func(name, want string) (bool, error) {
		if name == "" {
			return true, nil
		}
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil // missing file: re-download
			}
			return false, fmt.Errorf("stat %s: %w", path, err)
		}
		got, err := sha256File(path)
		if err != nil {
			return false, err
		}
		if got != want {
			return false, fmt.Errorf("transcript manifest hash mismatch for %s; refusing to treat corrupted evidence as valid", path)
		}
		return true, nil
	}

	okRaw, err := check(entry.RawFilename, entry.RawSHA256)
	if err != nil || !okRaw {
		return false, err
	}
	okCleaned, err := check(entry.CleanedFilename, entry.CleanedSHA256)
	if err != nil || !okCleaned {
		return false, err
	}
	return true, nil
}

// retryGraphCall retries throttling and transient server failures. It does not
// retry auth, consent, or not-found errors.
func retryGraphCall[T any](fn func() (T, error)) (T, error) {
	var zero T
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		value, err := fn()
		if err == nil {
			return value, nil
		}
		last = err
		if !isRetryableGraphError(err) {
			return zero, err
		}
		if attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * time.Second)
		}
	}
	return zero, last
}

func isRetryableGraphError(err error) bool {
	var httpErr *graph.HTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	return httpErr.StatusCode == 429 || httpErr.StatusCode >= 500
}

func isTenantTranscriptDisabled(err error) bool {
	var httpErr *graph.HTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	return httpErr.InnerErrorCode == "GraphAccessToTranscriptsDisabled"
}

func isAuthFailure(err error) bool {
	var httpErr *graph.HTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	// Missing scopes are caught by the HasScopes preflight. A per-meeting 403
	// is an access problem for that meeting and should warn, not abort.
	return httpErr.StatusCode == 401
}

func warnAcquire(out, errOut io.Writer, asJSON bool, subject, message string) {
	if asJSON {
		_ = json.NewEncoder(out).Encode(map[string]any{
			"status":  "warning",
			"subject": subject,
			"reason":  message,
		})
		return
	}
	fmt.Fprintf(errOut, "[WARN] %s: %s\n", subject, message)
}

func emitAcquireRecord(out io.Writer, asJSON bool, record map[string]any, plain string) {
	if asJSON {
		_ = json.NewEncoder(out).Encode(record)
		return
	}
	fmt.Fprintln(out, plain)
}
