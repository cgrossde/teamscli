// Package blobcache is an on-disk cache for binary blobs (inline images and
// SharePoint attachments) identified by 8-lowercase-hex-char keys.
// The cache lives at ~/.cache/teamscli/<profile>/blobs/.
package blobcache

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// MaxBytes is the maximum total size of the blob cache before eviction triggers.
const MaxBytes = 200 * 1024 * 1024 // 200 MiB

// knownExts is the ordered list of extensions we probe first for a cached
// blob. We fall back to a directory scan when none of these match, which
// covers Office documents and arbitrary SharePoint extensions.
var knownExts = []string{"", ".png", ".jpg", ".gif", ".webp", ".pdf", ".bin"}

// Cache is an on-disk blob store rooted at ~/.cache/teamscli/<profile>/blobs/.
type Cache struct {
	root string
	mu   sync.Mutex
}

// Open returns a Cache for the given profile, creating the directory if needed.
func Open(profile string) (*Cache, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("blobcache: home dir: %w", err)
	}
	root := filepath.Join(home, ".cache", "teamscli", profile, "blobs")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("blobcache: mkdir %s: %w", root, err)
	}
	return &Cache{root: root}, nil
}

// Path returns the full path where key+ext would be stored. Pure computation — no I/O.
func (c *Cache) Path(key, ext string) string {
	return filepath.Join(c.root, key[:2], key+ext)
}

// Has returns the full path when a blob exists on disk for key, or "" on miss.
// Probes the well-known extensions first; falls back to a directory scan when
// none match — keys for SharePoint documents may carry .pptx, .docx, .xlsx, etc.
func (c *Cache) Has(key string) string {
	for _, ext := range knownExts {
		p := c.Path(key, ext)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	// Fallback: scan the shard directory for any file whose name starts with key.
	shard := filepath.Join(c.root, key[:2])
	entries, err := os.ReadDir(shard)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), key) {
			return filepath.Join(shard, e.Name())
		}
	}
	return ""
}

// Put atomically writes data to the cache under key+ext, then evicts old
// entries if the total size exceeds MaxBytes.
func (c *Cache) Put(key, ext string, data []byte) (string, error) {
	if !IsValidKey(key) {
		return "", fmt.Errorf("blobcache: invalid key %q", key)
	}

	dest := c.Path(key, ext)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("blobcache: mkdir shard: %w", err)
	}

	tmp := dest + ".tmp"

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", fmt.Errorf("blobcache: write tmp: %w", err)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("blobcache: rename: %w", err)
	}

	c.evict()
	return dest, nil
}

// evict removes the oldest files when the total cache size exceeds MaxBytes.
// Must be called with c.mu held. Errors are logged and swallowed.
func (c *Cache) evict() {
	type entry struct {
		path  string
		size  int64
		mtime int64
	}

	var entries []entry
	var total int64

	_ = filepath.WalkDir(c.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		entries = append(entries, entry{path: path, size: fi.Size(), mtime: fi.ModTime().UnixNano()})
		total += fi.Size()
		return nil
	})

	if total <= MaxBytes {
		return
	}

	// Sort oldest first.
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].mtime < entries[j].mtime
	})

	for _, e := range entries {
		if total <= MaxBytes {
			break
		}
		if err := os.Remove(e.path); err != nil {
			slog.Warn("blobcache evict: remove failed", "path", e.path, "err", err)
			continue
		}
		total -= e.size
	}
}

// IsValidKey reports whether key is exactly 8 lowercase hex characters.
func IsValidKey(key string) bool {
	if len(key) != 8 {
		return false
	}
	for _, c := range key {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
