package cmd

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/blobcache"
	"github.com/cgrossde/teamscli/internal/browser"
	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
)

// sharePointFetchTimeout caps the headless-Chrome fetch — login redirect,
// shares-resolve, content download, base64 round-trip. PowerPoint decks
// over slow links can take 30–60s; cap at 180.
const sharePointFetchTimeout = 180 * time.Second

// readSharePoint downloads a https://*.sharepoint.com/... file via the
// teamscli Chrome session, dedupes via the local blob cache, and writes
// the bytes to the user's destination (current directory using the
// original filename by default, or `out` when specified).
func readSharePoint(ctx context.Context, w io.Writer, r graph.Ref, asJSON bool, profile string, out string) error {
	if r.URL == "" {
		return fmt.Errorf("SharePoint ref has empty URL")
	}

	// Cache key strips per-recipient query params so the same file shared
	// to different people maps to one cache entry.
	cacheKey := canonicalSharePointURL(r.URL)
	shortID := idcache.ShortID(cacheKey)

	cache := cacheFor(profile)
	bc, err := blobcache.Open(profile)
	if err != nil {
		return fmt.Errorf("open blob cache: %w", err)
	}

	cachePath := bc.Has(shortID)
	meta := idcache.BlobMeta{
		ShortID: shortID,
		Source:  "sharepoint",
		URL:     cacheKey,
	}
	if cache != nil {
		if cached, err := cache.ResolveBlob(shortID); err == nil {
			meta = cached
		}
	}

	if cachePath == "" {
		// Cache miss: invoke headless Chrome.
		fetchCtx, cancel := context.WithTimeout(ctx, sharePointFetchTimeout)
		defer cancel()

		headless := os.Getenv("TEAMSCLI_SHAREPOINT_HEADFUL") == ""
		file, err := browser.FetchSharePointFile(fetchCtx, r.URL, "", headless)
		if err != nil {
			return fmt.Errorf("fetch SharePoint file: %w\n"+
				"Tip: this tenant blocks programmatic SharePoint access; the browser path requires "+
				"a populated Chrome profile. Run `teamscli auth login` to refresh it.", err)
		}

		cachePath, err = bc.Put(shortID, file.Ext, file.Data)
		if err != nil {
			return fmt.Errorf("cache SharePoint file: %w", err)
		}

		meta = idcache.BlobMeta{
			ShortID: shortID,
			Source:  "sharepoint",
			URL:     cacheKey,
			Name:    file.Name,
		}
		if cache != nil {
			cache.UpsertBlob(meta)
		}
	}

	dest, err := resolveDownloadPath(out, meta.Name, "sharepoint-"+shortID, filepath.Ext(cachePath))
	if err != nil {
		return err
	}
	size, err := copyFile(cachePath, dest)
	if err != nil {
		return fmt.Errorf("write %s: %w", dest, err)
	}

	return emitBlobOutput(w, asJSON, shortID, meta, dest, size)
}

// canonicalSharePointURL strips per-recipient and per-session query parameters
// (`email`, `e`, `web`, `cid`, `ovuser`, `xsdata`, etc.) so the same file
// shared to different recipients hashes to one cache key. Path is preserved.
func canonicalSharePointURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	// Drop everything that varies by recipient or share token. The path itself
	// (and its sharing token) uniquely identifies the file.
	for _, k := range []string{"email", "e", "cid", "ovuser", "xsdata", "web", "wdLOR", "Embed"} {
		q.Del(k)
		// Some SP URLs use upper or mixed case; handle defensively.
		for key := range q {
			if strings.EqualFold(key, k) {
				q.Del(key)
			}
		}
	}
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String()
}
