// SharePoint file download via headless Chrome.
//
// SharePoint policy in this tenant strips file-read scopes (Files.Read.All,
// Sites.Read.All, MyFiles.Read) from any token minted by the public Graph
// PowerShell client we use for PKCE auth. Programmatic access via the
// /shares/u! endpoint therefore returns 403, regardless of which audience
// we target. The browser session, however, carries a full Office 365
// session cookie that DLP does not interfere with.
//
// FetchSharePointFile navigates Chrome to the given URL, waits for the
// SharePoint page to settle, then issues an in-page _api/v2.1/shares/u!
// chain to resolve and download the file. The bytes are returned via a
// base64 round-trip through the JS runtime — chromedp cannot pass raw
// binary across the protocol boundary.
package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// SharePointFile is the result of a SharePoint sharing-URL fetch.
type SharePointFile struct {
	Name string // file name as reported by SharePoint (e.g. "Deck.pptx")
	Ext  string // extension including the leading dot, e.g. ".pptx"
	Size int64  // size in bytes
	Data []byte // raw file contents
}

// MaxSharePointBytes caps the size of a downloadable SharePoint file.
// Beyond this the JS-side base64 trip becomes a memory hazard inside Chrome.
const MaxSharePointBytes = 150 * 1024 * 1024

// FetchSharePointFile navigates Chrome to fileURL using the teamscli Chrome
// profile and downloads the file via the SharePoint REST shares endpoint.
// profileDir overrides ~/.config/teamscli/chrome-profile when non-empty.
// The context deadline governs total execution; ~120s is sufficient for
// PowerPoint-sized files on a slow link.
func FetchSharePointFile(ctx context.Context, fileURL string, profileDir string, headless bool) (SharePointFile, error) {
	if profileDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return SharePointFile{}, fmt.Errorf("locating home directory: %w", err)
		}
		profileDir = filepath.Join(home, defaultProfileDir)
	}

	chromeBin, err := findChromeBinary()
	if err != nil {
		return SharePointFile{}, err
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromeBin),
		chromedp.UserDataDir(profileDir),
		chromedp.Flag("headless", headless),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.Flag("use-mock-keychain", false),
		chromedp.Flag("auto-select-certificate-for-urls",
			`{"pattern":"https://login.microsoftonline.com","filter":{"ISSUER":{"CN":"Acme Corp SSO CA G2"}}}`),
		chromedp.Flag("auto-select-certificate-for-urls",
			`{"pattern":"https://login.microsoft.com","filter":{"ISSUER":{"CN":"Acme Corp SSO CA G2"}}}`),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	cdpCtx, cdpCancel := chromedp.NewContext(allocCtx)
	defer cdpCancel()

	var raw string
	err = chromedp.Run(cdpCtx,
		chromedp.Navigate(fileURL),
		// Wait for SharePoint to land on a *.sharepoint.com page (it may bounce
		// through login.microsoftonline.com first). After that the browser has
		// the SP session cookies needed for the in-page fetch.
		chromedp.ActionFunc(func(ctx context.Context) error {
			return waitForSharePointHost(ctx, 60*time.Second)
		}),
		chromedp.ActionFunc(func(ctx context.Context) error {
			return fetchSharePointFile(ctx, fileURL, MaxSharePointBytes, &raw)
		}),
	)
	if err != nil {
		return SharePointFile{}, fmt.Errorf("browser automation failed: %w", err)
	}

	var resp struct {
		Error    string `json:"error"`
		Name     string `json:"name"`
		MIME     string `json:"mime"`
		Size     int64  `json:"size"`
		DataB64  string `json:"data_b64"`
		Truncate bool   `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return SharePointFile{}, fmt.Errorf("decode SharePoint fetch result: %w (raw: %.200s)", err, raw)
	}
	if resp.Error != "" {
		return SharePointFile{}, fmt.Errorf("SharePoint fetch: %s", resp.Error)
	}
	if resp.Truncate {
		return SharePointFile{}, fmt.Errorf("SharePoint file exceeds %d byte cap; use a browser to download manually", MaxSharePointBytes)
	}

	data, err := base64.StdEncoding.DecodeString(resp.DataB64)
	if err != nil {
		return SharePointFile{}, fmt.Errorf("decode SharePoint base64 payload: %w", err)
	}

	ext := extFromName(resp.Name)
	if ext == "" {
		ext = extFromMIME(resp.MIME)
	}
	if ext == "" {
		ext = ".bin"
	}

	return SharePointFile{
		Name: resp.Name,
		Ext:  ext,
		Size: int64(len(data)),
		Data: data,
	}, nil
}

// fetchSharePointFile runs the in-page JS that:
//  1. resolves driveId+itemId via _api/v2.1/shares/u!{b64(URL)}/driveItem
//  2. downloads the file content via .../driveItem/content
//  3. base64-encodes the bytes and returns a JSON envelope
//
// The endpoint and base64 trip are necessary because chromedp can't move
// raw binary across the runtime protocol boundary.
func fetchSharePointFile(ctx context.Context, fileURL string, maxBytes int64, out *string) error {
	script := fmt.Sprintf(`(async function() {
  const fileURL = %q;
  const maxBytes = %d;
  const loc = new URL(window.location.href);

  // Resolve driveId + itemId via the shares endpoint. The endpoint is on the
  // current SharePoint host (which may be the user's -my host after redirect).
  const b64url = btoa(fileURL).replace(/\+/g,'-').replace(/\//g,'_').replace(/=/g,'');

  // SharePoint exposes the API at /_api/v2.1/shares/u!... on every site path
  // we land on, including the bare host. Use the host-rooted form.
  const apiBase = loc.origin + '/_api/v2.1';

  const driveItemResp = await fetch(
    apiBase + '/shares/u!' + b64url + '/driveItem?$select=id,name,size,file,parentReference',
    { headers: { Accept: 'application/json' } }
  );
  if (!driveItemResp.ok) {
    return JSON.stringify({error: 'driveItem resolve failed: HTTP ' + driveItemResp.status + ' ' + (await driveItemResp.text()).slice(0, 300)});
  }
  const driveItem = await driveItemResp.json();
  if (driveItem.error) return JSON.stringify({error: 'driveItem error: ' + JSON.stringify(driveItem.error)});

  const driveId = driveItem.parentReference && driveItem.parentReference.driveId;
  const itemId  = driveItem.id;
  const name    = driveItem.name || '';
  const size    = driveItem.size || 0;
  const mime    = (driveItem.file && driveItem.file.mimeType) || '';

  if (!driveId || !itemId) return JSON.stringify({error: 'missing driveId or itemId in shares response'});
  if (size > maxBytes) return JSON.stringify({truncated: true, name, size, mime});

  // Download bytes.
  const contentResp = await fetch(apiBase + '/drives/' + driveId + '/items/' + itemId + '/content');
  if (!contentResp.ok) {
    return JSON.stringify({error: 'content fetch failed: HTTP ' + contentResp.status});
  }
  const buf = await contentResp.arrayBuffer();
  if (buf.byteLength > maxBytes) {
    return JSON.stringify({truncated: true, name, size: buf.byteLength, mime});
  }

  // Base64-encode in chunks; btoa on multi-MB strings throws. 32K bytes per chunk.
  const u8 = new Uint8Array(buf);
  let bin = '';
  const chunk = 0x8000;
  for (let i = 0; i < u8.length; i += chunk) {
    bin += String.fromCharCode.apply(null, u8.subarray(i, i + chunk));
  }
  const data_b64 = btoa(bin);

  return JSON.stringify({name, size: buf.byteLength, mime, data_b64});
})()`, fileURL, maxBytes)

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
		return fmt.Errorf("empty response from SharePoint fetch script")
	}
	// res.Value is a JSON-encoded string (the script returns a JSON string).
	// Unmarshal once to strip the outer JSON quoting.
	return json.Unmarshal(res.Value, out)
}

// waitForSharePointHost polls window.location.host until it ends with
// .sharepoint.com or the timeout elapses. SharePoint sharing links typically
// redirect through login.microsoftonline.com → the tenant SharePoint host.
func waitForSharePointHost(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		var host string
		if err := chromedp.Evaluate(`window.location.host`, &host).Do(ctx); err != nil {
			// Page may still be navigating; retry until deadline.
			if time.Now().After(deadline) {
				return fmt.Errorf("evaluate location.host: %w", err)
			}
		} else if strings.HasSuffix(strings.ToLower(host), ".sharepoint.com") {
			// Give the document one beat to settle so the SP API is reachable.
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for SharePoint page (last host: %q)", host)
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// extFromName returns the extension of a SharePoint file name including the dot.
func extFromName(name string) string {
	if name == "" {
		return ""
	}
	// Use net/url-style parsing first to strip any querystring SharePoint
	// might attach; then take the path extension.
	if u, err := url.Parse(name); err == nil && u.Path != "" {
		if ext := filepath.Ext(u.Path); ext != "" {
			return ext
		}
	}
	return filepath.Ext(name)
}

// extFromMIME returns the canonical extension for a MIME type, including the dot.
func extFromMIME(ct string) string {
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.TrimSpace(ct)
	if ct == "" || ct == "application/octet-stream" {
		return ""
	}
	if exts, err := mime.ExtensionsByType(ct); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}
