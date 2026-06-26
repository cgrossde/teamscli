package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/blobcache"
	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/cgrossde/teamscli/internal/sharepoint"
)

// identifyMessageBlobs scans m's HTML body and attachments and returns one
// MessageBlob per fetchable binary plus a body rewrite. NO network calls.
//
// When cache != nil, each blob is upserted into idcache.blob_map so
// `read blob:<id>` can later resolve URL+name without re-fetching the message.
//
// bodyOverride is non-empty when at least one inline image was identified;
// it replaces each <img> tag with the literal placeholder
// `[<displayName> → teamscli read blob:<id>]` so HTMLToText/HTMLToANSI
// preserve the marker through tag stripping.
func identifyMessageBlobs(
	cache *idcache.Cache,
	m graph.ChatMessage,
) (blobs []graph.MessageBlob, bodyOverride string) {
	replacements := make(map[string]string)

	// 1. Inline images (only in HTML bodies).
	if m.Body.ContentType == "html" {
		for _, u := range planea.ExtractInlineImageURLs(m.Body.Content) {
			objID := planea.InlineImageObjectID(u)
			if objID == "" {
				continue
			}
			nativeID := "image:" + objID
			id := idcache.ShortID(nativeID)
			displayName := imageDisplayName(u, objID)
			blobs = append(blobs, graph.MessageBlob{Source: "image", ID: id, URL: u, Name: ""})
			replacements[u] = fmt.Sprintf("[%s → teamscli read blob:%s]", displayName, id)
			if cache != nil {
				cache.UpsertBlob(idcache.BlobMeta{ShortID: id, Source: "image", URL: u, Name: ""})
			}
		}
	}

	// 2. SharePoint attachments.
	for _, att := range m.Attachments {
		if att.ContentURL == "" {
			continue
		}
		if sharepoint.TenantHostFromURL(att.ContentURL) == "" {
			continue
		}
		nativeID := "file:" + att.ContentURL
		id := idcache.ShortID(nativeID)
		blobs = append(blobs, graph.MessageBlob{Source: "attachment", ID: id, URL: att.ContentURL, Name: att.Name})
		if cache != nil {
			cache.UpsertBlob(idcache.BlobMeta{ShortID: id, Source: "attachment", URL: att.ContentURL, Name: att.Name})
		}
	}

	// 3. Body rewrite.
	if len(replacements) > 0 {
		bodyOverride = planea.RewriteInlineImageTags(m.Body.Content, replacements)
	}

	return blobs, bodyOverride
}

// reQueryParam matches common filename query parameters in URLs.
var reQueryParam = regexp.MustCompile(`(?i)[?&](?:filename|name)=([^&]+)`)

// reUnsafeChars matches characters not suitable for a display filename.
var reUnsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// imageDisplayName returns a short label for an inline image.
// If the URL has a query parameter `filename` or `name`, that value (sanitised) is used.
// Otherwise returns "image-<objID[:6]>.png". Length capped at 32.
func imageDisplayName(imgURL, objID string) string {
	if m := reQueryParam.FindStringSubmatch(imgURL); m != nil {
		name := filepath.Base(m[1])
		name = reUnsafeChars.ReplaceAllString(name, "")
		if name != "" {
			if len(name) > 32 {
				name = name[:32]
			}
			return name
		}
	}
	prefix := objID
	if len(prefix) > 6 {
		prefix = prefix[:6]
	}
	return "image-" + prefix + ".png"
}

// appendBlobLines writes one line per fetchable attachment blob.
// Only attachment-sourced blobs produce output; inline images are already
// inlined in the body via the rewrite.
func appendBlobLines(b *strings.Builder, blobs []graph.MessageBlob) {
	for _, blob := range blobs {
		if blob.Source != "attachment" {
			continue
		}
		label := blob.Name
		if label == "" {
			label = blob.URL
		}
		fmt.Fprintf(b, "  [file] %s\n  → teamscli read blob:%s\n", label, blob.ID)
	}
}

// buildAttBlobIDs constructs a per-attachment blob ID slice from the blobs list.
// attBlobIDs[i] = blob ID for m.Attachments[i], or "" if not fetchable.
func buildAttBlobIDs(m graph.ChatMessage, blobs []graph.MessageBlob) []string {
	attBlobIDs := make([]string, len(m.Attachments))
	for _, b := range blobs {
		if b.Source != "attachment" {
			continue
		}
		for i := range m.Attachments {
			if m.Attachments[i].ContentURL == b.URL {
				attBlobIDs[i] = b.ID
				break
			}
		}
	}
	return attBlobIDs
}

// readBlob is the read-blob dispatch: resolves metadata, checks cache, fetches
// on miss, and writes the bytes to the user's destination (current directory
// using the original filename by default, or `out` when specified).
func readBlob(ctx context.Context, w io.Writer, r graph.Ref, asJSON bool, profile string, out string) error {
	cache := cacheFor(profile)
	if cache == nil {
		return fmt.Errorf("blob:%s — id cache not available; run a list command to populate it", r.BlobID)
	}

	meta, err := cache.ResolveBlob(r.BlobID)
	if err != nil {
		return fmt.Errorf("blob:%s — not in cache; run `teamscli read <message-ref>` first to register the blob", r.BlobID)
	}

	bc, err := blobcache.Open(profile)
	if err != nil {
		return fmt.Errorf("open blob cache: %w", err)
	}

	cachePath := bc.Has(r.BlobID)
	if cachePath == "" {
		// Cache miss — fetch and persist.
		var data []byte
		var ext string

		switch meta.Source {
		case "image":
			if planea.IsHostedContent(meta.URL) {
				// Graph hostedContents proxy — fetch with Graph Bearer token.
				gc, gcErr := graph.NewClient(profile)
				if gcErr != nil {
					return gcErr
				}
				data, ext, err = graph.FetchHostedContent(ctx, gc, meta.URL)
			} else {
				// Direct api.asm.skype.com — fetch with SkypeToken.
				stm := planea.NewSkypeTokenManager(planea.NewTokenManager(profile))
				data, ext, err = planea.FetchInlineImage(ctx, stm, meta.URL)
			}
		case "attachment":
			tm := sharepoint.NewTokenManager(profile)
			data, ext, err = sharepoint.FetchBlob(ctx, tm, meta.URL)
		default:
			return fmt.Errorf("blob:%s — unknown source %q", r.BlobID, meta.Source)
		}
		if err != nil {
			return fmt.Errorf("fetch blob:%s: %w", r.BlobID, err)
		}

		cachePath, err = bc.Put(r.BlobID, ext, data)
		if err != nil {
			return fmt.Errorf("cache blob:%s: %w", r.BlobID, err)
		}
	}

	dest, err := resolveDownloadPath(out, meta.Name, "blob-"+r.BlobID, filepath.Ext(cachePath))
	if err != nil {
		return err
	}
	size, err := copyFile(cachePath, dest)
	if err != nil {
		return fmt.Errorf("write %s: %w", dest, err)
	}

	return emitBlobOutput(w, asJSON, r.BlobID, meta, dest, size)
}

// emitBlobOutput writes the blob resolution output to w.
// `path` is the user-facing destination (CWD or --out target), not the cache path.
func emitBlobOutput(w io.Writer, asJSON bool, id string, meta idcache.BlobMeta, path string, bytes int64) error {
	if asJSON {
		return json.NewEncoder(w).Encode(map[string]any{
			"id":     "blob:" + id,
			"source": meta.Source,
			"url":    meta.URL,
			"name":   meta.Name,
			"path":   path,
			"bytes":  bytes,
		})
	}
	label := meta.Name
	if label == "" {
		label = "(unnamed)"
	}
	fmt.Fprintf(w, "blob:   blob:%s\n", id)
	fmt.Fprintf(w, "source: %s\n", meta.Source)
	fmt.Fprintf(w, "name:   %s\n", label)
	fmt.Fprintf(w, "bytes:  %d\n", bytes)
	fmt.Fprintf(w, "path:   %s\n", path)
	return nil
}

// resolveDownloadPath computes the user-facing destination path for a blob.
//
// `out` is the value of --out (empty = current directory).
// `name` is the original filename reported by the source (may be empty).
// `fallbackBase` is used when `name` is empty (e.g. "blob:<id>").
// `ext` is the extension to suffix on the fallback base (including the leading dot).
//
// Rules:
//   - When `out` is empty: write `./<name>` (or `./<fallbackBase><ext>` when name is empty).
//   - When `out` is an existing directory: write `<out>/<name>`.
//   - Otherwise treat `out` as the literal destination filename.
//
// Refuses to overwrite an existing file at the resolved destination — the
// caller can either delete the file first or choose a different --out path.
func resolveDownloadPath(out, name, fallbackBase, ext string) (string, error) {
	base := name
	if base == "" {
		base = fallbackBase + ext
	}
	// Defensive: strip any path separators a malicious filename might carry.
	base = filepath.Base(base)

	var dest string
	switch {
	case out == "":
		dest = base
	default:
		if fi, err := os.Stat(out); err == nil && fi.IsDir() {
			dest = filepath.Join(out, base)
		} else {
			dest = out
		}
	}

	if _, err := os.Stat(dest); err == nil {
		return "", fmt.Errorf("refusing to overwrite existing file %s; pass --out <path> to choose a different destination", dest)
	}
	return dest, nil
}

// copyFile copies src to dst, returning the number of bytes written.
// dst must not exist (the caller has already verified non-overwrite policy).
func copyFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if dir := filepath.Dir(dst); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, err
		}
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return n, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return n, closeErr
	}
	return n, nil
}

// blobFileSize returns the file size at path, or 0 on error.
func blobFileSize(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.Size()
	}
	return 0
}

// formatMsgMaybePrettyWithBlobs formats a message with optional ANSI rendering and blob hints.
func formatMsgMaybePrettyWithBlobs(m graph.ChatMessage, containerRef string, pretty bool, attBlobIDs []string, blobs []graph.MessageBlob) string {
	if pretty && m.Body.ContentType == "html" && !graph.IsSystemEvent(m) {
		var b strings.Builder
		ts := m.CreatedDateTime
		if t, err := time.Parse(time.RFC3339, m.CreatedDateTime); err == nil {
			ts = t.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(&b, "%s · %s\n%s\n→ teamscli read %s:%s\n",
			graph.SenderName(m), ts,
			graph.HTMLToANSI(m.Body.Content),
			containerRef, m.ID,
		)
		appendBlobLines(&b, blobs)
		return b.String()
	}
	return graph.FormatMessageWithAttachmentBlobIDs(m, containerRef, attBlobIDs)
}
