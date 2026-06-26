package blobcache

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func openTestCache(t *testing.T) *Cache {
	t.Helper()
	return &Cache{root: t.TempDir()}
}

func TestPutHas_RoundTrip(t *testing.T) {
	c := openTestCache(t)
	data := []byte("hello blob")
	path, err := c.Put("a1b2c3d4", ".png", data)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := c.Has("a1b2c3d4"); got != path {
		t.Errorf("Has: got %q, want %q", got, path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("data mismatch")
	}
}

func TestPut_TwoCharShardExists(t *testing.T) {
	c := openTestCache(t)
	path, err := c.Put("deadbeef", ".bin", []byte("x"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	dir := filepath.Dir(path)
	if filepath.Base(dir) != "de" {
		t.Errorf("shard dir: got %q, want \"de\"", filepath.Base(dir))
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("shard dir not created: %v", err)
	}
}

func TestPut_NoTmpLeftAfterSuccess(t *testing.T) {
	c := openTestCache(t)
	_, err := c.Put("cafebabe", ".jpg", []byte("img"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	shardDir := filepath.Join(c.root, "ca")
	entries, _ := os.ReadDir(shardDir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Errorf("leftover .tmp file: %s", e.Name())
		}
	}
}

func TestPut_InvalidKeyRejected(t *testing.T) {
	c := openTestCache(t)
	_, err := c.Put("NOTHEX!!", ".bin", []byte("x"))
	if err == nil {
		t.Fatal("expected error for invalid key")
	}
}

func TestPut_EvictionTriggered(t *testing.T) {
	c := openTestCache(t)
	// Write 21 blobs of 10 MiB each = 210 MiB > MaxBytes(200 MiB).
	// After eviction, total must be <= MaxBytes.
	chunk := make([]byte, 10*1024*1024)
	var paths []string
	for i := 0; i < 21; i++ {
		key := fmt.Sprintf("%08x", i)
		path, err := c.Put(key, ".bin", chunk)
		if err != nil {
			t.Fatalf("Put %d: %v", i, err)
		}
		paths = append(paths, path)
	}
	// At least 10 blobs must survive (last 10 × 10 MiB = 100 MiB < MaxBytes).
	survivors := 0
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			survivors++
		}
	}
	if survivors < 10 {
		t.Errorf("eviction too aggressive: only %d survivors, expected >= 10", survivors)
	}
	// Total on disk must be <= MaxBytes.
	var total int64
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			total += fi.Size()
		}
	}
	if total > MaxBytes {
		t.Errorf("cache still over limit: %d bytes", total)
	}
}
