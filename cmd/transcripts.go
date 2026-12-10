package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/browser"
	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// Transcript scopes are opt-in. They are deliberately absent from the
// compiled-in default scope list so users without admin consent can still log
// in; --source auto selects the browser path when they are not granted.
const (
	scopeOnlineMeetingsRead = "OnlineMeetings.Read"
	scopeTranscriptRead     = "OnlineMeetingTranscript.Read.All"
)

type transcriptSource string

const (
	transcriptSourceAuto    transcriptSource = "auto"
	transcriptSourceGraph   transcriptSource = "graph"
	transcriptSourceBrowser transcriptSource = "browser"
)

type transcriptRefKind int

const (
	transcriptRefChat transcriptRefKind = iota
	transcriptRefTranscript
	transcriptRefEvent
	transcriptRefJoinURL
	transcriptRefOnlineMeetingID
	transcriptRefUnsupported
)

type transcriptFetchFlags struct {
	Profile       string
	Source        string
	ID            string
	Date          string
	VTT           bool
	JSON          bool
	Out           string
	Timeout       int
	ChromeProfile string
	NoHeadless    bool
}

type transcriptListFlags struct {
	Profile string
	JSON    bool
	Date    string
	Limit   int
}

type transcriptResult struct {
	Source          string
	Topic           string
	RecordingURL    string
	MeetingEnd      time.Time
	MeetingID       string
	TranscriptID    string
	CreatedDateTime string
	Plain           string
	VTT             string
	// Note explains a source fallback. It is rendered with the result (last
	// line of plain output, "note" field in JSON) instead of being written to
	// stderr, which the presenter buffers together with stdout.
	Note string
}

func classifyTranscriptRef(r graph.Ref) transcriptRefKind {
	switch r.Kind {
	case graph.RefChat:
		return transcriptRefChat
	case graph.RefTranscript:
		return transcriptRefTranscript
	case graph.RefEvent:
		return transcriptRefEvent
	case graph.RefMeeting:
		// A short ID resolves through the cache to a calendar event ID. Event
		// IDs start with AAMk or AQMk depending on the tenant; only Graph
		// online meeting IDs are reliably identifiable: they are base64 of
		// "1*<organizer>*…", which always starts with "MSo".
		switch {
		case strings.HasPrefix(r.MeetingID, "http://"), strings.HasPrefix(r.MeetingID, "https://"):
			return transcriptRefJoinURL
		case strings.HasPrefix(r.MeetingID, "MSo"):
			return transcriptRefOnlineMeetingID
		default:
			return transcriptRefEvent
		}
	default:
		return transcriptRefUnsupported
	}
}

func transcriptRequiredScopes(kind transcriptRefKind) []string {
	switch kind {
	case transcriptRefTranscript, transcriptRefOnlineMeetingID:
		return []string{scopeTranscriptRead}
	case transcriptRefEvent, transcriptRefJoinURL:
		return []string{scopeOnlineMeetingsRead, scopeTranscriptRead}
	default:
		return nil
	}
}

func transcriptBrowserSupported(kind transcriptRefKind) bool {
	switch kind {
	case transcriptRefChat, transcriptRefEvent, transcriptRefJoinURL:
		return true
	default:
		return false
	}
}

// transcriptScopeChecker is the subset of *graph.Client needed to choose a
// source. Keeping it small makes the selection logic unit-testable without a
// keychain or network.
type transcriptScopeChecker interface {
	HasScopes(scopes ...string) bool
}

// chooseTranscriptSource implements --source auto. It returns the chosen
// source plus a human-readable reason when a fallback happened. The caller
// attaches the reason to the result as its Note.
func chooseTranscriptSource(c transcriptScopeChecker, r graph.Ref, requested string) (transcriptSource, string, error) {
	kind := classifyTranscriptRef(r)
	if kind == transcriptRefUnsupported {
		return "", "", fmt.Errorf("unsupported transcript ref %q; use transcript:, event:, meeting:, or chat:", r.String())
	}

	switch transcriptSource(strings.ToLower(requested)) {
	case transcriptSourceGraph:
		if kind == transcriptRefChat {
			return "", "", fmt.Errorf("chat refs have no join URL and cannot use the Graph transcript path; use an event:/meeting: ref or omit --source")
		}
		return transcriptSourceGraph, "", nil

	case transcriptSourceBrowser:
		if !transcriptBrowserSupported(kind) {
			return "", "", fmt.Errorf("%s refs have no browser equivalent; use an event:/chat: ref or omit --source", kindName(kind))
		}
		return transcriptSourceBrowser, "", nil

	case "", transcriptSourceAuto:
		if kind == transcriptRefChat {
			return transcriptSourceBrowser, "", nil
		}
		if c.HasScopes(transcriptRequiredScopes(kind)...) {
			return transcriptSourceGraph, "", nil
		}
		if transcriptBrowserSupported(kind) {
			return transcriptSourceBrowser, "transcript scopes not granted; using browser source", nil
		}
		return "", "", fmt.Errorf(
			"%s refs require Graph transcript access — set TEAMSCLI_SCOPES to include %s %s, run: teamscli auth login, or use a chat:/event: ref",
			kindName(kind), scopeOnlineMeetingsRead, scopeTranscriptRead,
		)

	default:
		return "", "", fmt.Errorf("invalid --source %q; use auto, graph, or browser", requested)
	}
}

func kindName(kind transcriptRefKind) string {
	switch kind {
	case transcriptRefChat:
		return "chat:"
	case transcriptRefTranscript:
		return "transcript:"
	case transcriptRefEvent:
		return "event:"
	case transcriptRefJoinURL:
		return "meeting:<join-url>"
	case transcriptRefOnlineMeetingID:
		return "meeting:<online-meeting-id>"
	default:
		return "this"
	}
}

// resolveTranscriptMeeting returns the online meeting ID or join URL for a ref.
// Event refs are loaded so callers can use the subject, end time, and the
// occurrence date to select the right transcript.
func resolveTranscriptMeeting(ctx context.Context, c *graph.Client, r graph.Ref) (meetingID, joinURL string, event *graph.CalendarEvent, err error) {
	kind := classifyTranscriptRef(r)

	switch kind {
	case transcriptRefTranscript:
		return r.MeetingID, "", nil, nil

	case transcriptRefOnlineMeetingID:
		return r.MeetingID, "", nil, nil

	case transcriptRefJoinURL:
		return "", r.MeetingID, nil, nil

	case transcriptRefEvent:
		eventID := r.EventID
		if eventID == "" {
			eventID = r.MeetingID
		}
		e, err := graph.GetCalendarEvent(ctx, c, eventID)
		if err != nil {
			return "", "", nil, fmt.Errorf("load meeting event %s: %w", eventID, err)
		}
		if e.OnlineMeeting == nil || e.OnlineMeeting.JoinURL == "" {
			return "", "", nil, fmt.Errorf("event %s has no Teams join URL; use a chat: ref or a different meeting", eventID)
		}
		return "", e.OnlineMeeting.JoinURL, &e, nil

	case transcriptRefChat:
		return "", "", nil, fmt.Errorf("chat refs have no join URL; use an event:/meeting: ref for Graph, or keep the browser source")
	}

	return "", "", nil, fmt.Errorf("unsupported transcript ref %q", r.String())
}

func eventStartUTCDate(e graph.CalendarEvent) string {
	start := graph.EventStartTime(e)
	if start.IsZero() {
		return ""
	}
	return start.UTC().Format("2006-01-02")
}

// selectTranscript picks the transcript matching id/date, or the newest one.
func selectTranscript(list []graph.Transcript, id, date string) (graph.Transcript, error) {
	if id != "" {
		for _, t := range list {
			if t.ID == id {
				return t, nil
			}
		}
		return graph.Transcript{}, fmt.Errorf("transcript %s not found for this meeting — run: teamscli meetings transcripts <ref>", id)
	}

	if date != "" {
		filtered := make([]graph.Transcript, 0, len(list))
		for _, t := range list {
			if strings.HasPrefix(t.CreatedDateTime, date) {
				filtered = append(filtered, t)
			}
		}
		if len(filtered) == 0 {
			return graph.Transcript{}, fmt.Errorf("no transcript for this meeting on %s — run: teamscli meetings transcripts <ref> to list available transcripts", date)
		}
		list = filtered
	}

	sort.SliceStable(list, func(i, j int) bool {
		ti, ei := parseTranscriptTime(list[i].CreatedDateTime)
		tj, ej := parseTranscriptTime(list[j].CreatedDateTime)
		if ei == nil && ej == nil {
			return ti.After(tj)
		}
		return list[i].CreatedDateTime > list[j].CreatedDateTime
	})
	return list[0], nil
}

func parseTranscriptTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339, value)
}

func fetchTranscript(ctx context.Context, profile string, r graph.Ref, flags transcriptFetchFlags) (transcriptResult, error) {
	client, err := graph.NewClient(profile)
	if err != nil {
		return transcriptResult{}, fmt.Errorf("auth: %w; run: teamscli auth login", err)
	}
	return fetchTranscriptWithClient(ctx, client, r, flags)
}

func fetchTranscriptWithClient(ctx context.Context, client *graph.Client, r graph.Ref, flags transcriptFetchFlags) (transcriptResult, error) {
	source, reason, err := chooseTranscriptSource(client, r, flags.Source)
	if err != nil {
		return transcriptResult{}, err
	}

	if source == transcriptSourceBrowser {
		result, err := fetchBrowserTranscript(ctx, client, r, flags)
		if err != nil {
			return transcriptResult{}, withNote(reason, err)
		}
		result.Note = reason
		return result, nil
	}

	result, err := fetchGraphTranscript(ctx, client, r, flags)
	if err == nil {
		return result, nil
	}

	// Auto mode falls back only on permission, consent, and not-found
	// failures. Auth, throttling, and server errors must surface.
	if flags.Source == "" || strings.EqualFold(flags.Source, string(transcriptSourceAuto)) {
		if graphFallbackEligible(err) && transcriptBrowserSupported(classifyTranscriptRef(r)) {
			const note = "Graph transcript access failed; using browser source"
			fb, fbErr := fetchBrowserTranscript(ctx, client, r, flags)
			if fbErr != nil {
				return transcriptResult{}, withNote(note, fbErr)
			}
			fb.Note = note
			return fb, nil
		}
	}
	return transcriptResult{}, wrapTranscriptGraphError(err)
}

// withNote prefixes a fallback explanation to a failure so the user sees why
// the browser source was tried before the underlying error.
func withNote(note string, err error) error {
	if note == "" {
		return err
	}
	return fmt.Errorf("%s: %w", note, err)
}

// wrapTranscriptGraphError turns Graph failures into corrective guidance.
// It preserves the wrapped error so errors.Is/errors.As still work.
func wrapTranscriptGraphError(err error) error {
	if err == nil {
		return nil
	}

	var httpErr *graph.HTTPError
	if errors.As(err, &httpErr) {
		switch {
		case httpErr.StatusCode == 401:
			return fmt.Errorf("transcript request failed: authentication expired — run: teamscli auth login")
		case httpErr.StatusCode == 403 && httpErr.InnerErrorCode == "GraphAccessToTranscriptsDisabled":
			return fmt.Errorf("Graph transcript access is disabled for this tenant — ask a Teams admin to enable \"Graph API access to transcripts\"")
		case httpErr.StatusCode == 403 && httpErr.InnerErrorCode == "SpeakerAttributionNotAllowed":
			return fmt.Errorf("speaker-attributed transcripts are disabled for this tenant and the unattributed fallback failed: %w", err)
		case httpErr.StatusCode == 403:
			return fmt.Errorf("transcript access denied — add %s %s to TEAMSCLI_SCOPES with admin consent, then run: teamscli auth login", scopeOnlineMeetingsRead, scopeTranscriptRead)
		case httpErr.StatusCode == 404:
			return fmt.Errorf("meeting or transcript not found or expired — run: teamscli meetings list to find another meeting")
		case httpErr.StatusCode == 429:
			return fmt.Errorf("Microsoft Graph throttled the transcript request — retry later")
		}
	}

	if errors.Is(err, graph.ErrNoTranscripts) {
		return fmt.Errorf("no transcripts found — the meeting may not have been transcribed, may have expired, or transcription may be disabled")
	}
	if errors.Is(err, graph.ErrOnlineMeetingNotFound) {
		return fmt.Errorf("no online meeting found for that join URL — the meeting may have expired or you may not have access")
	}
	return err
}

func graphFallbackEligible(err error) bool {
	var httpErr *graph.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == 403 || httpErr.StatusCode == 404
	}
	return errors.Is(err, graph.ErrOnlineMeetingNotFound)
}

func fetchGraphTranscript(ctx context.Context, client *graph.Client, r graph.Ref, flags transcriptFetchFlags) (transcriptResult, error) {
	meetingID, joinURL, event, err := resolveTranscriptMeeting(ctx, client, r)
	if err != nil {
		return transcriptResult{}, err
	}
	if meetingID == "" {
		meetingID, err = graph.ResolveOnlineMeetingID(ctx, client, joinURL)
		if err != nil {
			return transcriptResult{}, err
		}
	}

	var chosen graph.Transcript
	if r.Kind == graph.RefTranscript {
		if flags.ID != "" && flags.ID != r.TranscriptID {
			return transcriptResult{}, fmt.Errorf("--id %s does not match ref transcript %s", flags.ID, r.TranscriptID)
		}
		chosen = graph.Transcript{ID: r.TranscriptID, MeetingID: meetingID}
	} else {
		list, err := graph.ListMeetingTranscripts(ctx, client, meetingID)
		if err != nil {
			return transcriptResult{}, err
		}
		date := flags.Date
		if date == "" && event != nil {
			date = eventStartUTCDate(*event)
		}
		chosen, err = selectTranscript(list, flags.ID, date)
		if err != nil {
			return transcriptResult{}, err
		}
	}

	content, err := graph.GetTranscriptVTT(ctx, client, meetingID, chosen.ID)
	if err != nil {
		return transcriptResult{}, err
	}

	result := transcriptResult{
		Source:          string(transcriptSourceGraph),
		MeetingID:       meetingID,
		TranscriptID:    chosen.ID,
		CreatedDateTime: chosen.CreatedDateTime,
		Plain:           graph.ParseVTTToText(content),
		VTT:             string(content),
	}
	if event != nil {
		result.Topic = event.Subject
		result.MeetingEnd = graph.EventEndTime(*event)
	}
	return result, nil
}

func fetchBrowserTranscript(ctx context.Context, client *graph.Client, r graph.Ref, flags transcriptFetchFlags) (transcriptResult, error) {
	if flags.VTT {
		return transcriptResult{}, fmt.Errorf("--vtt is only available on the Graph transcript path; omit --vtt or grant transcript scopes and use --source graph")
	}
	if flags.ID != "" {
		return transcriptResult{}, fmt.Errorf("--id selects a Graph transcript and is not available on the browser path; use --date or --recording-url")
	}

	var (
		chatID     string
		topic      string
		meetingEnd time.Time
		event      *graph.CalendarEvent
	)

	switch classifyTranscriptRef(r) {
	case transcriptRefChat:
		chatID = r.ChatID
	case transcriptRefEvent, transcriptRefJoinURL:
		var joinURL string
		var err error
		_, joinURL, event, err = resolveTranscriptMeeting(ctx, client, r)
		if err != nil {
			return transcriptResult{}, err
		}
		if event != nil {
			topic = event.Subject
			meetingEnd = graph.EventEndTime(*event)
		}
		chatID = graph.MeetingChatID(joinURL)
		if chatID == "" {
			return transcriptResult{}, fmt.Errorf("join URL has no meeting chat ID; use a chat: ref or the Graph source")
		}
	default:
		return transcriptResult{}, fmt.Errorf("%s refs have no browser equivalent; use an event:/chat: ref", kindName(classifyTranscriptRef(r)))
	}

	from, to, scoped, err := browserRecordingWindow(flags.Date, event)
	if err != nil {
		return transcriptResult{}, err
	}

	var recordingURL string
	if scoped {
		recs, err := graph.FindAllMeetingRecordings(ctx, client, chatID)
		if err != nil && !errors.Is(err, graph.ErrNoRecording) {
			return transcriptResult{}, fmt.Errorf("scanning meeting chat for recordings: %w", err)
		}
		rec, ok := selectRecording(recs, from, to)
		if !ok {
			return transcriptResult{}, fmt.Errorf("no completed recording for this meeting between %s and %s (UTC) in chat %s\n"+
				"The occurrence may not have been recorded — run: teamscli meetings recordings chat:%s",
				from.UTC().Format("2006-01-02 15:04"), to.UTC().Format("2006-01-02 15:04"), chatID, chatID)
		}
		recordingURL = rec.URL
		if topic == "" {
			if ch, err := graph.GetChat(ctx, client, chatID); err == nil {
				topic = ch.Topic
			}
		}
	} else {
		info, err := graph.FindMeetingRecordingURL(ctx, client, chatID)
		if err != nil {
			if errors.Is(err, graph.ErrNoRecording) {
				return transcriptResult{}, fmt.Errorf("no completed recording found in chat %s\n"+
					"The meeting must have been recorded and the recording must be marked 'success'.\n"+
					"System messages (callRecordingEventMessageDetail) are only visible in meeting-type chats.", chatID)
			}
			return transcriptResult{}, fmt.Errorf("scanning meeting chat for recording: %w", err)
		}
		recordingURL = info.RecordingURL
		topic = info.Topic
		meetingEnd = info.MeetingEnd
	}

	timeout := flags.Timeout
	if timeout <= 0 {
		timeout = 90
	}
	scrapeCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	scraped, err := browser.ScrapeTranscript(scrapeCtx, recordingURL, flags.ChromeProfile, !flags.NoHeadless)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "access denied") {
			return transcriptResult{}, err
		}
		return transcriptResult{}, fmt.Errorf("transcript scrape failed: %w\n"+
			"Tip: run 'teamscli auth login' to refresh the Chrome profile session, then retry.", err)
	}

	return transcriptResult{
		Source:       string(transcriptSourceBrowser),
		Topic:        topic,
		RecordingURL: recordingURL,
		MeetingEnd:   meetingEnd,
		Plain:        scraped.Plain,
	}, nil
}

// recordingPostGrace bounds how long after an occurrence ends its
// recording-complete chat message may be posted. The message arrives after the
// recording is processed, not when the meeting ends.
const recordingPostGrace = 6 * time.Hour

// browserRecordingWindow returns the time range a recording-complete message
// must fall in to belong to the requested occurrence. --date wins over the
// event, matching the Graph path. scoped is false when neither is set, in
// which case the newest recording in the chat is used.
func browserRecordingWindow(date string, event *graph.CalendarEvent) (from, to time.Time, scoped bool, err error) {
	if date != "" {
		day, err := time.Parse("2006-01-02", date)
		if err != nil {
			return time.Time{}, time.Time{}, false, fmt.Errorf("--date: invalid date %q: use YYYY-MM-DD", date)
		}
		return day, day.Add(24 * time.Hour), true, nil
	}
	if event == nil {
		return time.Time{}, time.Time{}, false, nil
	}
	start, end := graph.EventStartTime(*event), graph.EventEndTime(*event)
	if start.IsZero() || end.IsZero() {
		return time.Time{}, time.Time{}, false, fmt.Errorf("event has no start or end time; use --date or --recording-url")
	}
	return start, end.Add(recordingPostGrace), true, nil
}

// selectRecording returns the newest recording posted within [from, to].
// Graph hosted-content URLs are skipped: the browser scrape needs a SharePoint
// URL.
func selectRecording(recs []graph.MeetingRecording, from, to time.Time) (graph.MeetingRecording, bool) {
	var best graph.MeetingRecording
	for _, rec := range recs {
		if rec.CreatedAt.Before(from) || rec.CreatedAt.After(to) {
			continue
		}
		if strings.HasPrefix(rec.URL, "https://graph.microsoft.com") {
			continue
		}
		if best.URL == "" || rec.CreatedAt.After(best.CreatedAt) {
			best = rec
		}
	}
	return best, best.URL != ""
}

// runTranscriptRecordingURL handles `meetings transcript --recording-url`,
// which bypasses meeting/chat discovery and scrapes the given SharePoint URL.
func runTranscriptRecordingURL(c *cobra.Command, recordingURL string, flags transcriptFetchFlags) error {
	if flags.VTT {
		return fmt.Errorf("--vtt is not available with --recording-url; the browser scrape returns plain text")
	}
	if strings.EqualFold(flags.Source, string(transcriptSourceGraph)) {
		return fmt.Errorf("--recording-url uses the browser source; omit --source graph")
	}
	if err := validateTranscriptOutPath(flags.Out); err != nil {
		return err
	}

	timeout := flags.Timeout
	if timeout <= 0 {
		timeout = 90
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()

	scraped, err := browser.ScrapeTranscript(ctx, recordingURL, flags.ChromeProfile, !flags.NoHeadless)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "access denied") {
			return err
		}
		return fmt.Errorf("transcript scrape failed: %w\n"+
			"Tip: run 'teamscli auth login' to refresh the Chrome profile session, then retry.", err)
	}

	result := transcriptResult{
		Source:       string(transcriptSourceBrowser),
		RecordingURL: recordingURL,
		Plain:        scraped.Plain,
	}
	return renderTranscript(c.OutOrStdout(), result, flags)
}

// runTranscriptFetch is the RunE body for `meetings transcript`.
func runTranscriptFetch(c *cobra.Command, args []string, flags transcriptFetchFlags) error {
	profile := flags.Profile
	if profile == "" {
		var err error
		profile, err = keychain.ResolveDefault()
		if err != nil {
			return fmt.Errorf("no profile — run: teamscli auth login")
		}
	}
	flags.Profile = profile

	r, err := graph.ParseRef(args[0], cacheFor(profile))
	if err != nil {
		return err
	}

	// Validate --out before fetching, so a bad path fails immediately instead
	// of after the browser scrape.
	if err := validateTranscriptOutPath(flags.Out); err != nil {
		return err
	}

	ctx := context.Background()
	result, err := fetchTranscript(ctx, profile, r, flags)
	if err != nil {
		return err
	}
	return renderTranscript(c.OutOrStdout(), result, flags)
}

func renderTranscript(w io.Writer, result transcriptResult, flags transcriptFetchFlags) error {
	payload := result.Plain
	if flags.VTT {
		payload = result.VTT
	}

	if flags.Out != "" {
		path, err := writeTranscriptFile(flags.Out, payload, flags.VTT, transcriptFileBase(result))
		if err != nil {
			return err
		}
		if flags.JSON {
			obj := transcriptJSON(result, flags)
			obj["path"] = path
			return json.NewEncoder(w).Encode(obj)
		}
		fmt.Fprintf(w, "wrote: %s\n", path)
		if result.Note != "" {
			fmt.Fprintf(w, "note: %s\n", result.Note)
		}
		return nil
	}

	if flags.JSON {
		return json.NewEncoder(w).Encode(transcriptJSON(result, flags))
	}

	if flags.VTT {
		_, err := fmt.Fprint(w, result.VTT)
		return err
	}

	if result.Topic != "" {
		fmt.Fprintf(w, "=== %s ===\n\n", result.Topic)
	}
	if !result.MeetingEnd.IsZero() {
		fmt.Fprintf(w, "Meeting ended: %s\n\n", result.MeetingEnd.Local().Format("2006-01-02 15:04"))
	}
	fmt.Fprintln(w, result.Plain)
	if result.Note != "" {
		fmt.Fprintf(w, "\nnote: %s\n", result.Note)
	}
	return nil
}

func transcriptJSON(result transcriptResult, flags transcriptFetchFlags) map[string]any {
	meetingEnd := ""
	if !result.MeetingEnd.IsZero() {
		meetingEnd = result.MeetingEnd.Format(time.RFC3339)
	}
	obj := map[string]any{
		"topic":           result.Topic,
		"recordingUrl":    result.RecordingURL,
		"meetingEnd":      meetingEnd,
		"source":          result.Source,
		"meetingId":       result.MeetingID,
		"transcriptId":    result.TranscriptID,
		"createdDateTime": result.CreatedDateTime,
	}
	if flags.VTT {
		obj["vtt"] = result.VTT
	} else {
		obj["transcript"] = result.Plain
	}
	if result.Note != "" {
		obj["note"] = result.Note
	}
	return obj
}

// transcriptFileBase names a file the same way acquire-transcripts does. The
// browser path has no transcript ID, so the recording URL identifies it.
func transcriptFileBase(result transcriptResult) string {
	id := result.TranscriptID
	if id == "" {
		id = result.RecordingURL
	}
	return transcriptArtifactBase(result.Topic, result.CreatedDateTime, id)
}

// outIsDir reports whether out names a directory: an existing one, or a path
// with a trailing separator.
func outIsDir(out string) bool {
	if strings.HasSuffix(out, "/") || strings.HasSuffix(out, string(os.PathSeparator)) {
		return true
	}
	fi, err := os.Stat(out)
	return err == nil && fi.IsDir()
}

// validateTranscriptOutPath fails before any network or browser work when the
// --out path cannot be used.
func validateTranscriptOutPath(out string) error {
	if out == "" {
		return nil
	}
	if outIsDir(out) {
		if err := os.MkdirAll(out, 0o700); err != nil {
			return fmt.Errorf("create output directory %s: %w", out, err)
		}
		return nil
	}
	if dir := filepath.Dir(out); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create output directory %s: %w", dir, err)
		}
	}
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("refusing to overwrite existing file %s; choose another --out path", out)
	}
	return nil
}

// writeTranscriptFile writes payload with 0600 permissions and refuses to
// overwrite. If out names a directory (existing or trailing slash), the file
// is base+ext inside it.
func writeTranscriptFile(out, payload string, vtt bool, base string) (string, error) {
	ext := ".txt"
	if vtt {
		ext = ".vtt"
	}
	dest := out
	if outIsDir(out) {
		dest = filepath.Join(out, base+ext)
	}

	if dir := filepath.Dir(dest); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("create output directory %s: %w", dir, err)
		}
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("refusing to overwrite existing file %s; choose another --out path", dest)
		}
		return "", fmt.Errorf("write %s: %w", dest, err)
	}
	if _, err := io.WriteString(f, payload); err != nil {
		_ = f.Close()
		_ = os.Remove(dest)
		return "", fmt.Errorf("write %s: %w", dest, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dest)
		return "", fmt.Errorf("close %s: %w", dest, err)
	}
	return dest, nil
}

// readTranscriptRef implements `teamscli read transcript:<mid>:<tid>`.
func readTranscriptRef(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON bool, outPath, profile string) error {
	flags := transcriptFetchFlags{
		Profile: profile,
		Source:  string(transcriptSourceAuto),
		JSON:    asJSON,
		Out:     outPath,
	}
	if err := validateTranscriptOutPath(outPath); err != nil {
		return err
	}
	result, err := fetchTranscriptWithClient(ctx, c, r, flags)
	if err != nil {
		return err
	}
	return renderTranscript(w, result, flags)
}

// ── transcripts list ────────────────────────────────────────────────────────

func newMeetingsTranscriptsCmd() *cobra.Command {
	var flags transcriptListFlags

	cmd := &cobra.Command{
		Use:   "transcripts <event:eventId | meeting:<join-url> | meeting:<onlineMeetingId> | transcript:<meetingId>:<transcriptId>>",
		Short: "List transcripts for a Teams meeting (Graph)",
		Long: `List the transcripts attached to a meeting using the delegated Graph
transcript API. Requires OnlineMeetings.Read and OnlineMeetingTranscript.Read.All
in TEAMSCLI_SCOPES; users without those scopes should use
'teamscli meetings transcript chat:<chatId>' instead.

The ref can be a calendar event, a Teams join URL, an online meeting ID, or an
existing transcript ref. The meeting ID is resolved automatically.`,
		Example: `  teamscli meetings transcripts event:AAMkADI2YWY...
  teamscli meetings transcripts meeting:https://teams.microsoft.com/l/meetup-join/...
  teamscli meetings transcripts meeting:<online-meeting-id>
  teamscli meetings transcripts transcript:<meeting-id>:<transcript-id>
  teamscli meetings transcripts event:AAMkADI2YWY... --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return runTranscriptsList(c, args, flags)
		},
	}

	cmd.Flags().StringVar(&flags.Profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&flags.JSON, "json", false, "emit NDJSON (one object per transcript)")
	cmd.Flags().StringVar(&flags.Date, "date", "", "filter by createdDateTime UTC date (YYYY-MM-DD)")
	cmd.Flags().IntVar(&flags.Limit, "limit", 0, "max transcripts to list (default: all)")
	return cmd
}

func runTranscriptsList(c *cobra.Command, args []string, flags transcriptListFlags) error {
	profile := flags.Profile
	if profile == "" {
		var err error
		profile, err = keychain.ResolveDefault()
		if err != nil {
			return fmt.Errorf("no profile — run: teamscli auth login")
		}
	}

	r, err := graph.ParseRef(args[0], cacheFor(profile))
	if err != nil {
		return err
	}
	kind := classifyTranscriptRef(r)
	if kind == transcriptRefChat {
		return fmt.Errorf("chat refs cannot list transcripts; use an event:/meeting: ref, or fetch with: teamscli meetings transcript %s", args[0])
	}
	if kind == transcriptRefUnsupported {
		return fmt.Errorf("unsupported transcript ref %q; use event:, meeting:, or transcript:", args[0])
	}

	client, err := graph.NewClient(profile)
	if err != nil {
		return fmt.Errorf("auth: %w; run: teamscli auth login", err)
	}
	if !client.HasScopes(transcriptRequiredScopes(kind)...) {
		return fmt.Errorf(
			"listing transcripts requires Graph scopes %s %s — add them to TEAMSCLI_SCOPES, run: teamscli auth login, or use: teamscli meetings transcript %s",
			scopeOnlineMeetingsRead, scopeTranscriptRead, args[0],
		)
	}

	ctx := context.Background()
	meetingID, joinURL, _, err := resolveTranscriptMeeting(ctx, client, r)
	if err != nil {
		return wrapTranscriptGraphError(err)
	}
	if meetingID == "" {
		meetingID, err = graph.ResolveOnlineMeetingID(ctx, client, joinURL)
		if err != nil {
			return wrapTranscriptGraphError(err)
		}
	}

	list, err := graph.ListMeetingTranscripts(ctx, client, meetingID)
	if err != nil {
		if errors.Is(err, graph.ErrNoTranscripts) {
			return fmt.Errorf("no transcripts found — the meeting may not have been transcribed, may have expired, or transcription may be disabled")
		}
		return wrapTranscriptGraphError(err)
	}

	if flags.Date != "" {
		filtered := make([]graph.Transcript, 0, len(list))
		for _, t := range list {
			if strings.HasPrefix(t.CreatedDateTime, flags.Date) {
				filtered = append(filtered, t)
			}
		}
		list = filtered
		if len(list) == 0 {
			return fmt.Errorf("no transcripts for this meeting on %s", flags.Date)
		}
	}
	if flags.Limit > 0 && len(list) > flags.Limit {
		list = list[:flags.Limit]
	}

	w := c.OutOrStdout()
	if flags.JSON {
		enc := json.NewEncoder(w)
		for _, t := range list {
			ref := "transcript:" + meetingID + ":" + t.ID
			if err := enc.Encode(map[string]any{
				"meetingId":       meetingID,
				"id":              t.ID,
				"createdDateTime": t.CreatedDateTime,
				"ref":             ref,
			}); err != nil {
				return err
			}
		}
		return nil
	}

	for _, t := range list {
		ts := t.CreatedDateTime
		if parsed, err := parseTranscriptTime(t.CreatedDateTime); err == nil {
			ts = parsed.Local().Format("2006-01-02 15:04")
		}
		ref := "transcript:" + meetingID + ":" + t.ID
		fmt.Fprintf(w, "%s  %s\n", ts, ref)
		fmt.Fprintf(w, "    → teamscli meetings transcript %s\n\n", ref)
	}
	return nil
}
