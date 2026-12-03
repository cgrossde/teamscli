// Package browser provides headless-Chrome automation for content that is not
// accessible via the Microsoft Graph API due to missing admin consent.
//
// All functions in this package require a Chrome/Chromium binary and a
// pre-populated user-data directory that has the corporate SSO session. The teamscli
// auth login command populates ~/.config/teamscli/chrome-profile with the cert
// auto-selection args and the AAD session, which gives single-sign-on access to
// SharePoint without a separate token exchange.
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/cgrossde/teamscli/internal/chrome"
)

// NewChromeContext returns a chromedp context on profileDir. It opens a tab in
// a Chrome already running on that profile (Chrome allows one instance per
// profile directory) or else launches one with the shared teamscli switches.
// Callers must hold chrome.Lock.
func NewChromeContext(ctx context.Context, profileDir string, headless bool) (context.Context, func(), error) {
	if endpoint := runningChromeDebugger(profileDir); endpoint.debuggerURL != "" {
		targetID, err := createChromeTarget(endpoint.port)
		if err != nil {
			return nil, nil, fmt.Errorf("opening tab in active Chrome profile: %w", err)
		}
		allocCtx, allocCancel := chromedp.NewRemoteAllocator(ctx, endpoint.debuggerURL, chromedp.NoModifyURL)
		cdpCtx, cdpCancel := chromedp.NewContext(allocCtx, chromedp.WithTargetID(targetID))
		return cdpCtx, func() {
			cdpCancel()
			allocCancel()
			closeChromeTarget(endpoint.port, targetID)
		}, nil
	}

	chromeBin, err := chrome.FindBinary()
	if err != nil {
		return nil, nil, err
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromeBin),
		chromedp.UserDataDir(profileDir),
		chromedp.Flag("headless", headless),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
	)
	// chromedp keeps one value per flag name, so the repeated
	// certificate-pattern switch is appended to the command line directly.
	var certArgs []string
	for _, s := range chrome.Switches() {
		switch {
		case s.Name == chrome.AutoSelectCertificate:
			certArgs = append(certArgs, s.Arg())
		case s.Name == "use-mock-keychain":
			// A false chromedp flag removes its default true switch. Passing
			// the string "false" would leave the mock-keychain switch present.
			opts = append(opts, chromedp.Flag(s.Name, false))
		case s.Name == "disable-features":
			// chromedp's default list already includes Translate; replacing
			// it would drop the other features chromedp disables.
		case s.Value == "":
			opts = append(opts, chromedp.Flag(s.Name, true))
		default:
			opts = append(opts, chromedp.Flag(s.Name, s.Value))
		}
	}
	opts = append(opts, chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) {
		// NewExecAllocator appends about:blank after rendering flags.
		// Keep repeated switches before that first URL.
		last := len(cmd.Args) - 1
		args := make([]string, 0, len(cmd.Args)+len(certArgs))
		args = append(args, cmd.Args[:last]...)
		args = append(args, certArgs...)
		args = append(args, cmd.Args[last])
		cmd.Args = args
	}))
	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	cdpCtx, cdpCancel := chromedp.NewContext(allocCtx)
	return cdpCtx, func() {
		cdpCancel()
		allocCancel()
	}, nil
}

type chromeDebuggerEndpoint struct {
	debuggerURL string
	port        string
}

func runningChromeDebugger(profileDir string) chromeDebuggerEndpoint {
	var ports []string
	if data, err := os.ReadFile(filepath.Join(profileDir, "DevToolsActivePort")); err == nil {
		if lines := strings.Split(string(data), "\n"); len(lines) > 0 {
			ports = append(ports, strings.TrimSpace(lines[0]))
		}
	}

	if lockTarget, err := os.Readlink(filepath.Join(profileDir, "SingletonLock")); err == nil {
		if dash := strings.LastIndexByte(lockTarget, '-'); dash >= 0 && dash+1 < len(lockTarget) {
			pid := lockTarget[dash+1:]
			if command, err := exec.Command("ps", "-ww", "-p", pid, "-o", "command=").Output(); err == nil {
				if port := remoteDebuggingPort(string(command)); port != "" {
					ports = append(ports, port)
				}
			}
		}
	}

	for _, port := range ports {
		if debuggerURL := debuggerURLForPort(port); debuggerURL != "" {
			return chromeDebuggerEndpoint{debuggerURL: debuggerURL, port: port}
		}
	}
	return chromeDebuggerEndpoint{}
}

func remoteDebuggingPort(command string) string {
	const prefix = "--remote-debugging-port="
	start := strings.Index(command, prefix)
	if start < 0 {
		return ""
	}
	value := command[start+len(prefix):]
	if end := strings.IndexAny(value, " \t\r\n"); end >= 0 {
		value = value[:end]
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return ""
	}
	return value
}

func debuggerURLForPort(port string) string {
	client := http.Client{Timeout: time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/json/version")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var version struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&version); err != nil {
		return ""
	}
	return version.WebSocketDebuggerURL
}

func createChromeTarget(port string) (target.ID, error) {
	req, err := http.NewRequest(http.MethodPut, "http://127.0.0.1:"+port+"/json/new?about:blank", nil)
	if err != nil {
		return "", err
	}
	client := http.Client{Timeout: time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("DevTools returned HTTP %d", resp.StatusCode)
	}
	var page struct {
		ID target.ID `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return "", err
	}
	if page.ID == "" {
		return "", fmt.Errorf("DevTools returned an empty target ID")
	}
	return page.ID, nil
}

func closeChromeTarget(port string, targetID target.ID) {
	client := http.Client{Timeout: time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/json/close/" + string(targetID))
	if err == nil {
		_ = resp.Body.Close()
	}
}

// TranscriptResult holds the result of a transcript scrape.
type TranscriptResult struct {
	// Plain is the assembled plain text with speaker labels.
	Plain string
	// VTT is unused in the browser-fetch path; kept for API compatibility.
	VTT string
}

// ScrapeTranscript fetches the full transcript for a SharePoint/Stream recording
// by navigating to recordingURL in headless Chrome (to establish the SharePoint
// session), then issuing SharePoint REST API calls from within the page context
// using the session cookies.
//
// The approach uses three chained API calls, all authenticated by SharePoint
// session cookies from the Chrome profile populated by teamscli auth login:
//
//  1. shares/u!{base64url(recordingURL)}/driveItem  → driveId + itemId
//  2. _api/v2.1/drives/{driveId}/items/{itemId}/media/transcripts  → transcriptId
//  3. …/media/transcripts/{txId}/streamContent?format=json  → full JSON with speaker attribution
//
// The JSON transcript schema is http://stream.office.com/schemas/transcript.json.
// Each entry has speakerDisplayName, text, startOffset, and endOffset.
//
// profileDir overrides ~/.config/teamscli/chrome-profile. Pass "" for default.
// The context deadline governs total execution; 60s is sufficient.
func ScrapeTranscript(ctx context.Context, recordingURL string, profileDir string, headless bool) (TranscriptResult, error) {
	if profileDir == "" {
		profileDir = chrome.ProfileDir()
	}

	unlock, err := chrome.Lock(ctx, nil)
	if err != nil {
		return TranscriptResult{}, err
	}
	defer unlock()

	cdpCtx, cdpCancel, err := NewChromeContext(ctx, profileDir, headless)
	if err != nil {
		return TranscriptResult{}, err
	}
	defer cdpCancel()

	var jsonBody string

	err = chromedp.Run(cdpCtx,
		// Navigate to the recording page. This establishes the SharePoint SSO
		// session from the Chrome profile, which all subsequent fetch() calls
		// inside the page will use via cookies.
		chromedp.Navigate(recordingURL),

		// Wait until the page has settled enough that SharePoint's own auth
		// cookies are active. We detect this by waiting for the main player
		// element or a known nav element to appear.
		chromedp.ActionFunc(func(ctx context.Context) error {
			return waitForText(ctx, "Read transcript", 30*time.Second)
		}),

		// Execute the three-step API chain from within the page (uses SP cookies).
		chromedp.ActionFunc(func(ctx context.Context) error {
			return fetchTranscriptJSON(ctx, recordingURL, &jsonBody)
		}),
	)
	if err != nil {
		return TranscriptResult{}, fmt.Errorf("browser automation failed: %w", err)
	}

	entries, err := parseTranscriptJSON(jsonBody)
	if err != nil {
		return TranscriptResult{}, fmt.Errorf("parsing transcript: %w", err)
	}
	if len(entries) == 0 {
		return TranscriptResult{}, fmt.Errorf("transcript is empty — the recording may not have a transcript yet")
	}

	return TranscriptResult{Plain: renderPlainText(entries)}, nil
}

// fetchTranscriptJSON runs the three SharePoint API calls from within the page
// context (so they use the session cookies) and stores the raw JSON in *out.
func fetchTranscriptJSON(ctx context.Context, recordingURL string, out *string) error {
	// The JS resolves driveId+itemId from the recording URL, lists transcripts,
	// then downloads the full speaker-attributed JSON.
	// The `shares/u!{base64url(url)}/driveItem` endpoint resolves any SharePoint
	// file URL to its driveId and itemId without needing the URL's path structure.
	script := fmt.Sprintf(`(async function() {
  const recordingURL = %q;
  // After navigation the browser is on the fully-resolved stream.aspx URL.
  // Use window.location for path parsing (has /personal/... prefix) but pass
  // the original recordingURL to the shares endpoint (it accepts any SP URL).
  const loc = new URL(window.location.href);
  const m = loc.pathname.match(/^(\/personal\/[^\/]+)/);
  if (!m) return JSON.stringify({error: 'cannot parse site path from: ' + loc.pathname});
  const sitePath = m[1];

  // Step 1: resolve driveId + itemId via the shares endpoint.
  // base64url-encode the original recording URL (any SP file URL works here).
  const b64 = btoa(recordingURL).replace(/\+/g,'-').replace(/\//g,'_').replace(/=/g,'');
  const driveItemResp = await fetch(
    loc.origin + sitePath + '/_api/v2.1/shares/u!' + b64 + '/driveItem?$select=id,parentReference',
    { headers: { Accept: 'application/json' } }
  );
  if (!driveItemResp.ok) return JSON.stringify({error: 'driveItem resolve failed: ' + driveItemResp.status});
  const driveItem = await driveItemResp.json();
  if (driveItem.error) return JSON.stringify({error: 'driveItem error: ' + JSON.stringify(driveItem.error)});

  const driveId = driveItem.parentReference?.driveId;
  const itemId  = driveItem.id;
  if (!driveId || !itemId) return JSON.stringify({error: 'missing driveId or itemId'});

  // Step 2: list transcripts for this item.
  const base = loc.origin + sitePath + '/_api/v2.1/drives/' + driveId + '/items/' + itemId;
  const listResp = await fetch(base + '/media/transcripts', { headers: { Accept: 'application/json' } });
  if (!listResp.ok) return JSON.stringify({error: 'transcripts list failed: ' + listResp.status});
  const list = await listResp.json();
  if (!list.value || list.value.length === 0) return JSON.stringify({error: 'no transcripts found for this recording'});

  // Pick the default transcript, or the first.
  const tx = list.value.find(t => t.isDefault) || list.value[0];

  // Step 3: fetch the full speaker-attributed JSON transcript.
  const contentResp = await fetch(
    base + '/media/transcripts/' + tx.id + '/streamContent?format=json'
  );
  if (!contentResp.ok) return JSON.stringify({error: 'streamContent failed: ' + contentResp.status});
  return await contentResp.text();
})()`, recordingURL)

	// chromedp.Evaluate does not await Promises. Use the cdproto runtime action
	// directly with AwaitPromise=true so our async IIFE is properly resolved.
	var res *runtime.RemoteObject
	if err := chromedp.ActionFunc(func(ctx context.Context) error {
		var err error
		var exceptionDetails *runtime.ExceptionDetails
		res, exceptionDetails, err = runtime.Evaluate(script).
			WithAwaitPromise(true).
			WithReturnByValue(true).
			Do(ctx)
		if err != nil {
			return err
		}
		if exceptionDetails != nil {
			return fmt.Errorf("JS exception: %s", exceptionDetails.Text)
		}
		return nil
	}).Do(ctx); err != nil {
		return err
	}
	if res == nil || len(res.Value) == 0 {
		return fmt.Errorf("empty response from transcript fetch script")
	}
	// res.Value is a JSON-encoded string (because the script returns a JSON string).
	// Unmarshal once to strip the outer JSON string quoting.
	return json.Unmarshal(res.Value, out)
}

// ── Parsing ───────────────────────────────────────────────────────────────────

// transcriptEntry is one spoken segment.
type transcriptEntry struct {
	speaker string
	text    string
}

// streamTranscript is the shape of the stream.office.com transcript JSON.
type streamTranscript struct {
	Schema  string `json:"$schema"`
	Entries []struct {
		Text               string  `json:"text"`
		SpeakerDisplayName string  `json:"speakerDisplayName"`
		StartOffset        string  `json:"startOffset"`
		Confidence         float64 `json:"confidence"`
	} `json:"entries"`
}

func parseTranscriptJSON(raw string) ([]transcriptEntry, error) {
	// Check for API-level error returned from the JS.
	if strings.HasPrefix(strings.TrimSpace(raw), `{"error"`) {
		var e struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &e); err == nil && e.Error != "" {
			return nil, fmt.Errorf("%s", e.Error)
		}
	}

	var tx streamTranscript
	if err := json.Unmarshal([]byte(raw), &tx); err != nil {
		return nil, fmt.Errorf("decoding transcript JSON: %w (raw: %.120s)", err, raw)
	}

	entries := make([]transcriptEntry, 0, len(tx.Entries))
	for _, e := range tx.Entries {
		text := strings.TrimSpace(e.Text)
		if text == "" {
			continue
		}
		entries = append(entries, transcriptEntry{
			speaker: strings.TrimSpace(e.SpeakerDisplayName),
			text:    text,
		})
	}
	return entries, nil
}

// ── Rendering ─────────────────────────────────────────────────────────────────

// renderPlainText formats entries as speaker-labelled paragraphs.
// Consecutive entries from the same speaker are concatenated under one label.
func renderPlainText(entries []transcriptEntry) string {
	var b strings.Builder
	lastSpeaker := ""
	for _, e := range entries {
		if e.speaker != lastSpeaker {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(e.speaker)
			b.WriteString(": ")
			lastSpeaker = e.speaker
		} else {
			b.WriteByte(' ')
		}
		b.WriteString(e.text)
	}
	return strings.TrimSpace(b.String())
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// waitForText polls until a visible element with exactly the given trimmed
// innerText appears, or until timeout elapses.
func waitForText(ctx context.Context, text string, timeout time.Duration) error {
	script := fmt.Sprintf(`(function(){
  for (var el of document.querySelectorAll('*')) {
    if (el.offsetParent === null) continue;
    if ((el.innerText || el.textContent || '').trim() === %q) return true;
  }
  return false;
})()`, text)
	deadline := time.Now().Add(timeout)
	for {
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %q — SSO session may need refresh (run: teamscli auth login)", text)
		}
		var found bool
		if err := chromedp.Evaluate(script, &found).Do(ctx); err != nil {
			return err
		}
		if found {
			return nil
		}
		if err := chromedp.Sleep(1 * time.Second).Do(ctx); err != nil {
			return err
		}
	}
}
