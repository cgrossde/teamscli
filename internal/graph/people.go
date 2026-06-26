package graph

import (
	"context"
	"fmt"
	"net/url"

	"github.com/cgrossde/teamscli/internal/idcache"
)

// User represents a Microsoft 365 user.
type User struct {
	ID                string `json:"id"`
	DisplayName       string `json:"displayName"`
	UserPrincipalName string `json:"userPrincipalName"`
	Mail              string `json:"mail,omitempty"`
	JobTitle          string `json:"jobTitle,omitempty"`
	Department        string `json:"department,omitempty"`
}

const userSelect = "id,displayName,userPrincipalName,mail,jobTitle"

// GetMe returns the authenticated user's profile.
//
// Results are cached per-profile in the idcache SQLite database for up to 24h.
// The first call within a process hits the DB; subsequent calls within the same
// process return the in-memory copy. Network is only hit on a cache miss or
// when the cached entry is stale.
func GetMe(ctx context.Context, c *Client) (User, error) {
	if c.cache != nil {
		if cached, err := c.cache.GetCachedMe(); err == nil && cached != nil {
			return User{
				ID:                cached.ID,
				DisplayName:       cached.DisplayName,
				UserPrincipalName: cached.UserPrincipalName,
				Mail:              cached.Mail,
				JobTitle:          cached.JobTitle,
			}, nil
		}
	}

	var u User
	if err := c.Get(ctx, "/me?$select="+userSelect, &u); err != nil {
		return User{}, fmt.Errorf("get /me: %w", err)
	}

	if c.cache != nil {
		_ = c.cache.SetCachedMe(idcache.CachedMe{
			ID:                u.ID,
			DisplayName:       u.DisplayName,
			UserPrincipalName: u.UserPrincipalName,
			Mail:              u.Mail,
			JobTitle:          u.JobTitle,
		})
	}
	return u, nil
}

// GetUser returns a user by UPN or email address.
func GetUser(ctx context.Context, c *Client, upnOrEmail string) (User, error) {
	var u User
	path := "/users/" + url.PathEscape(upnOrEmail) + "?$select=" + userSelect
	if err := c.Get(ctx, path, &u); err != nil {
		return User{}, fmt.Errorf("get /users/%s: %w", upnOrEmail, err)
	}
	return u, nil
}

// SearchPeople finds users matching query.
// Step 1: /me/people (no ConsistencyLevel required).
// Step 2: /users?$filter=startsWith(displayName,'...') (no ConsistencyLevel required).
// Results are merged and deduplicated by ID; up to 10 are returned.
func SearchPeople(ctx context.Context, c *Client, query string) ([]User, error) {
	merged := make(map[string]User)

	// Step 1: /me/people
	peoplePath := "/me/people?$search=" + url.QueryEscape(`"`+query+`"`) +
		"&$select=" + userSelect + "&$top=10"
	var peoplePage struct {
		Value []User `json:"value"`
	}
	if err := c.Get(ctx, peoplePath, &peoplePage); err != nil {
		// Non-fatal: log and continue to step 2.
		_ = err
	} else {
		for _, u := range peoplePage.Value {
			if u.ID != "" {
				merged[u.ID] = u
			}
		}
	}

	// Step 2: /users?$filter=startsWith(displayName,'query')
	filterPath := "/users?$filter=startsWith(displayName,'" + url.QueryEscape(query) + "')" +
		"&$select=" + userSelect + "&$top=10"
	var usersPage struct {
		Value []User `json:"value"`
	}
	if err := c.Get(ctx, filterPath, &usersPage); err != nil {
		// Non-fatal if step 1 already returned results.
		if len(merged) == 0 {
			return nil, fmt.Errorf("search users: %w", err)
		}
	} else {
		for _, u := range usersPage.Value {
			if u.ID != "" {
				merged[u.ID] = u
			}
		}
	}

	results := make([]User, 0, len(merged))
	for _, u := range merged {
		results = append(results, u)
		if len(results) == 10 {
			break
		}
	}
	return results, nil
}
