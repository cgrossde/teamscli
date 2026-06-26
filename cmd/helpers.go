package cmd

import "github.com/cgrossde/teamscli/internal/idcache"

// cacheFor opens the idcache for the given profile. Returns nil on error;
// callers must nil-guard before use (cache is best-effort).
func cacheFor(profile string) *idcache.Cache {
	if profile == "" {
		return nil
	}
	c, _ := idcache.Open(profile)
	return c
}

// shortRef returns the short-ID form of a native ID for use in plain-text
// drill-down hints. When origID is true, returns the native ID unchanged.
func shortRef(nativeID string, origID bool) string {
	if origID {
		return nativeID
	}
	return idcache.ShortID(nativeID)
}
