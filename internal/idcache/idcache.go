// Package idcache maintains a per-profile SQLite database that maps short
// 8-hex-char IDs to the full native Microsoft Graph IDs and vice-versa.
//
// Short IDs are derived deterministically:
//
//	sha256(nativeID) → take first 4 bytes → encode as 8 lowercase hex chars
//
// Because the mapping is deterministic, callers can generate a short ID
// without consulting the DB (e.g. to print it in output). The DB is required
// only for reverse-lookup (short → native).
//
// The DB file lives at:
//
//	~/.config/teamscli/<profile>/ids.db
package idcache

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite" // register "sqlite" driver
)

// Kind identifies the type of a cached entity.
type Kind string

const (
	KindUser    Kind = "user"
	KindTeam    Kind = "team"
	KindChannel Kind = "channel"
	KindChat    Kind = "chat"
	KindMeeting Kind = "meeting"
	KindMail    Kind = "mail"
	KindThread  Kind = "thread"
	KindBlob    Kind = "blob"
	KindFolder  Kind = "folder"
)

// Entry is one row in the id_map table.
type Entry struct {
	ShortID  string
	Kind     Kind
	NativeID string
	Display  string
	// UPN is non-empty only for KindUser entries; used when constructing Graph
	// API paths (Graph accepts UPN or GUID interchangeably for /users/{}).
	UPN      string
	LastSeen time.Time
}

// Cache is an open connection to one profile's id database.
type Cache struct {
	db *sql.DB
	mu sync.Mutex

	// cachedMe is an in-process copy of the /me response, populated on first
	// successful call to GetCachedMe or SetCachedMe within this process.
	cachedMe *CachedMe
}

// CachedMe holds the fields from /me that callers need without making a
// network request.
type CachedMe struct {
	ID                string    `json:"id"`
	DisplayName       string    `json:"displayName"`
	UserPrincipalName string    `json:"userPrincipalName"`
	Mail              string    `json:"mail,omitempty"`
	JobTitle          string    `json:"jobTitle,omitempty"`
	CachedAt          time.Time `json:"cachedAt"`
}

var (
	openMu    sync.Mutex
	openCaches = map[string]*Cache{}
)

// Open returns the Cache for the given profile, opening/creating the DB file
// if needed. Multiple calls with the same profile return the same instance.
func Open(profile string) (*Cache, error) {
	openMu.Lock()
	defer openMu.Unlock()
	if c, ok := openCaches[profile]; ok {
		return c, nil
	}
	path, err := dbPath(profile)
	if err != nil {
		return nil, err
	}
	db, err := openDB(path)
	if err != nil {
		return nil, err
	}
	c := &Cache{db: db}
	openCaches[profile] = c
	return c, nil
}

// openDB opens (or creates) a SQLite database at path, applies the schema
// migration, and returns the open *sql.DB. Callers are responsible for closing.
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_journal=WAL&_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("idcache: open %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// ShortID derives the short ID for a native ID without touching the DB.
func ShortID(nativeID string) string {
	sum := sha256.Sum256([]byte(nativeID))
	return hex.EncodeToString(sum[:4])
}

// Upsert inserts or updates an entry. Called as a side-effect of list/show
// commands; never blocks the caller on failure (errors are silently ignored
// by the callers via UpsertSilent).
func (c *Cache) Upsert(e Entry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.Exec(`
		INSERT INTO id_map (short_id, kind, native_id, display, upn, last_seen)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(short_id, kind) DO UPDATE SET
			display   = excluded.display,
			upn       = excluded.upn,
			last_seen = excluded.last_seen
	`, e.ShortID, string(e.Kind), e.NativeID, e.Display, e.UPN, e.LastSeen.Unix())
	return err
}

// UpsertSilent calls Upsert and discards any error. Suitable for side-effect
// population where a cache failure must never break a command.
func (c *Cache) UpsertSilent(e Entry) {
	_ = c.Upsert(e) //nolint:errcheck
}

// DeleteByNativeID removes the cache entry for the given native ID and kind.
// Used after a Graph operation that invalidates an ID (e.g. message move).
// Best-effort: errors are silently ignored by callers via DeleteByNativeIDSilent.
func (c *Cache) DeleteByNativeID(nativeID string, kind Kind) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.Exec(`DELETE FROM id_map WHERE native_id = ? AND kind = ?`, nativeID, string(kind))
	return err
}

// DeleteByNativeIDSilent calls DeleteByNativeID and discards any error.
func (c *Cache) DeleteByNativeIDSilent(nativeID string, kind Kind) {
	_ = c.DeleteByNativeID(nativeID, kind)
}

const cursorTTL = 24 * time.Hour

// StoreCursor stores a raw pagination cursor URL and returns an 8-char hex short ID.
// Returns "" on any error — callers fall back to emitting the raw URL.
func (c *Cache) StoreCursor(raw string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	short := hex.EncodeToString(b[:])
	exp := time.Now().Add(cursorTTL).Unix()
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.Exec(
		`INSERT OR REPLACE INTO cursor_cache (short_id, raw_url, expires_at) VALUES (?, ?, ?)`,
		short, raw, exp,
	)
	if err != nil {
		return ""
	}
	// Opportunistically prune expired rows (best-effort).
	_, _ = c.db.Exec(`DELETE FROM cursor_cache WHERE expires_at < ?`, time.Now().Unix())
	return short
}

// ResolveCursor looks up a short cursor ID and returns the raw URL.
// Returns ("", ErrNotFound) when not found or expired.
func (c *Cache) ResolveCursor(short string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var raw string
	var exp int64
	err := c.db.QueryRow(
		`SELECT raw_url, expires_at FROM cursor_cache WHERE short_id = ?`, short,
	).Scan(&raw, &exp)
	if err == sql.ErrNoRows {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if time.Now().Unix() > exp {
		_, _ = c.db.Exec(`DELETE FROM cursor_cache WHERE short_id = ?`, short)
		return "", ErrNotFound
	}
	return raw, nil
}

// Resolve looks up a short ID (8 hex chars) and returns the full Entry.
// Returns ErrNotFound if unknown.
func (c *Cache) Resolve(shortID string, kind Kind) (Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.db.QueryRow(`
		SELECT short_id, kind, native_id, display, upn, last_seen
		FROM id_map WHERE short_id = ? AND kind = ?
	`, shortID, string(kind))
	return scanEntry(row)
}

// ResolveNative returns the Entry for a native ID (reverse lookup).
// Returns ErrNotFound if not in the cache.
func (c *Cache) ResolveNative(nativeID string, kind Kind) (Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.db.QueryRow(`
		SELECT short_id, kind, native_id, display, upn, last_seen
		FROM id_map WHERE native_id = ? AND kind = ?
	`, nativeID, string(kind))
	return scanEntry(row)
}

// ResolveAny looks up a short ID across all kinds. Used for the `id` command
// when the user doesn't supply a kind prefix.
func (c *Cache) ResolveAny(shortID string) (Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.db.QueryRow(`
		SELECT short_id, kind, native_id, display, upn, last_seen
		FROM id_map WHERE short_id = ?
		ORDER BY last_seen DESC LIMIT 1
	`, shortID)
	return scanEntry(row)
}

// ResolveNativeAny looks up a native ID across all kinds.
func (c *Cache) ResolveNativeAny(nativeID string) (Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.db.QueryRow(`
		SELECT short_id, kind, native_id, display, upn, last_seen
		FROM id_map WHERE native_id = ?
		ORDER BY last_seen DESC LIMIT 1
	`, nativeID)
	return scanEntry(row)
}

// ErrNotFound is returned when the requested ID is not in the cache.
var ErrNotFound = fmt.Errorf("idcache: not found")

// IsShortID reports whether s looks like a short ID (exactly 8 lowercase hex chars).
func IsShortID(s string) bool {
	if len(s) != 8 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// KindedShortID returns the canonical short ID with its kind prefix: "<kind>:<8hex>".
// This is the form used in all output (plain-text and JSON short_id fields).
// The DB stores only the bare 8-hex portion as the primary key.
func KindedShortID(kind Kind, nativeID string) string {
	return string(kind) + ":" + ShortID(nativeID)
}

// ParseKindedShortID splits a "<kind>:<8hex>" string into its components.
// Returns ("", "", false) if the input is not a valid kinded short ID.
func ParseKindedShortID(s string) (Kind, string, bool) {
	for _, k := range []Kind{KindUser, KindTeam, KindChannel, KindChat, KindMeeting, KindFolder} {
		prefix := string(k) + ":"
		if len(s) == len(prefix)+8 && s[:len(prefix)] == prefix {
			bare := s[len(prefix):]
			if IsShortID(bare) {
				return k, bare, true
			}
		}
	}
	return "", "", false
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func scanEntry(row *sql.Row) (Entry, error) {
	var e Entry
	var kind string
	var lastSeen int64
	err := row.Scan(&e.ShortID, &kind, &e.NativeID, &e.Display, &e.UPN, &lastSeen)
	if err == sql.ErrNoRows {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, fmt.Errorf("idcache: scan: %w", err)
	}
	e.Kind = Kind(kind)
	e.LastSeen = time.Unix(lastSeen, 0)
	return e, nil
}

func dbPath(profile string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("idcache: home dir: %w", err)
	}
	dir := filepath.Join(home, ".config", "teamscli", profile)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("idcache: mkdir %s: %w", dir, err)
	}
	return filepath.Join(dir, "ids.db"), nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS id_map (
			short_id  TEXT NOT NULL,
			kind      TEXT NOT NULL,
			native_id TEXT NOT NULL,
			display   TEXT NOT NULL DEFAULT '',
			upn       TEXT NOT NULL DEFAULT '',
			last_seen INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (short_id, kind),
			UNIQUE (native_id, kind)
		);
		CREATE INDEX IF NOT EXISTS idx_id_map_native ON id_map(native_id);
		CREATE TABLE IF NOT EXISTS me_cache (
			id      INTEGER PRIMARY KEY CHECK (id = 1),
			payload TEXT    NOT NULL,
			saved   INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS cursor_cache (
			short_id   TEXT    NOT NULL PRIMARY KEY,
			raw_url    TEXT    NOT NULL,
			expires_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_cursor_expires ON cursor_cache(expires_at);
		CREATE TABLE IF NOT EXISTS blob_map (
			short_id   TEXT NOT NULL PRIMARY KEY,
			source     TEXT NOT NULL,
			url        TEXT NOT NULL,
			name       TEXT NOT NULL DEFAULT '',
			expires_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_blob_expires ON blob_map(expires_at);
	`)
	return err
}

const blobMapTTL = 30 * 24 * time.Hour

// BlobMeta holds the metadata for one cached blob.
type BlobMeta struct {
	ShortID string // 8-hex (NOT prefixed with "blob:")
	Source  string // "image" or "attachment"
	URL     string
	Name    string // attachment filename; "" for inline images
}

// UpsertBlob stores or refreshes blob metadata. Returns the ShortID for
// caller convenience. Best-effort: returns "" on any error.
func (c *Cache) UpsertBlob(meta BlobMeta) string {
	exp := time.Now().Add(blobMapTTL).Unix()
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.Exec(
		`INSERT OR REPLACE INTO blob_map (short_id, source, url, name, expires_at) VALUES (?, ?, ?, ?, ?)`,
		meta.ShortID, meta.Source, meta.URL, meta.Name, exp,
	)
	if err != nil {
		return ""
	}
	// Opportunistically prune expired rows (best-effort).
	_, _ = c.db.Exec(`DELETE FROM blob_map WHERE expires_at < ?`, time.Now().Unix())
	return meta.ShortID
}

// ResolveBlob looks up blob metadata by 8-hex short ID.
// Returns ErrNotFound when missing or expired.
func (c *Cache) ResolveBlob(shortID string) (BlobMeta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var meta BlobMeta
	var exp int64
	err := c.db.QueryRow(
		`SELECT short_id, source, url, name, expires_at FROM blob_map WHERE short_id = ?`, shortID,
	).Scan(&meta.ShortID, &meta.Source, &meta.URL, &meta.Name, &exp)
	if err == sql.ErrNoRows {
		return BlobMeta{}, ErrNotFound
	}
	if err != nil {
		return BlobMeta{}, err
	}
	if time.Now().Unix() > exp {
		_, _ = c.db.Exec(`DELETE FROM blob_map WHERE short_id = ?`, shortID)
		return BlobMeta{}, ErrNotFound
	}
	// Opportunistically prune expired rows (best-effort).
	_, _ = c.db.Exec(`DELETE FROM blob_map WHERE expires_at < ?`, time.Now().Unix())
	return meta, nil
}

// meTTL is how long a cached /me response is considered fresh.
const meTTL = 24 * time.Hour

// GetCachedMe returns the cached /me response if it exists and is less than
// meTTL old. Returns (nil, nil) on a cache miss or stale entry — the caller
// should then call /me and store the result with SetCachedMe.
func (c *Cache) GetCachedMe() (*CachedMe, error) {
	c.mu.Lock()
	if c.cachedMe != nil && time.Since(c.cachedMe.CachedAt) < meTTL {
		me := *c.cachedMe
		c.mu.Unlock()
		return &me, nil
	}
	c.mu.Unlock()

	var payload string
	var savedSec int64
	err := c.db.QueryRow(`SELECT payload, saved FROM me_cache WHERE id = 1`).Scan(&payload, &savedSec)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("idcache: read me_cache: %w", err)
	}
	if time.Since(time.Unix(savedSec, 0)) >= meTTL {
		return nil, nil // stale
	}
	var me CachedMe
	if err := json.Unmarshal([]byte(payload), &me); err != nil {
		return nil, fmt.Errorf("idcache: decode me_cache: %w", err)
	}
	c.mu.Lock()
	c.cachedMe = &me
	c.mu.Unlock()
	return &me, nil
}

// SetCachedMe persists a /me response to disk. Subsequent calls to
// GetCachedMe within the same process skip the DB read via the in-memory copy.
func (c *Cache) SetCachedMe(me CachedMe) error {
	me.CachedAt = time.Now()
	payload, err := json.Marshal(me)
	if err != nil {
		return fmt.Errorf("idcache: encode me_cache: %w", err)
	}
	_, err = c.db.Exec(
		`INSERT INTO me_cache (id, payload, saved) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, saved = excluded.saved`,
		string(payload), me.CachedAt.Unix(),
	)
	if err != nil {
		return fmt.Errorf("idcache: write me_cache: %w", err)
	}
	c.mu.Lock()
	c.cachedMe = &me
	c.mu.Unlock()
	return nil
}
