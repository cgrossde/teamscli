package sharepoint

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/cgrossde/teamscli/internal/blobcache"
)

// FetchBlob downloads a SharePoint file using a tenant-scoped bearer token.
// Returns (data, ext, err) where ext is the file extension including the dot.
func FetchBlob(ctx context.Context, tm *TokenManager, fileURL string) ([]byte, string, error) {
	host := TenantHostFromURL(fileURL)
	if host == "" {
		return nil, "", fmt.Errorf("not a SharePoint URL: %s", fileURL)
	}

	bearer, err := tm.GetToken(ctx, host)
	if err != nil {
		return nil, "", fmt.Errorf("get SharePoint token: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build SharePoint GET request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("User-Agent", "teamscli")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("GET SharePoint blob: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, "", fmt.Errorf("SharePoint GET %s: HTTP %d: %s", fileURL, resp.StatusCode, string(snippet))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(blobcache.MaxBytes)+1))
	if err != nil {
		return nil, "", fmt.Errorf("read SharePoint blob body: %w", err)
	}
	if len(data) > blobcache.MaxBytes {
		return nil, "", fmt.Errorf("blob exceeds %d MB cap: %s", blobcache.MaxBytes/1024/1024, fileURL)
	}

	ext := extFromResponse(resp, fileURL)
	return data, ext, nil
}

// extFromResponse derives a file extension from the response Content-Type,
// falling back to the URL path extension, and finally ".bin".
func extFromResponse(resp *http.Response, fileURL string) string {
	ct := resp.Header.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.TrimSpace(ct)
	if ct != "" && ct != "application/octet-stream" {
		if exts, err := mime.ExtensionsByType(ct); err == nil && len(exts) > 0 {
			return exts[0]
		}
	}

	// Fall back to URL path extension.
	if u, err := url.Parse(fileURL); err == nil {
		if ext := filepath.Ext(u.Path); ext != "" {
			return ext
		}
	}

	return ".bin"
}
