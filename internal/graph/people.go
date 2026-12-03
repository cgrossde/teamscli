package graph

import (
	"context"
	"fmt"
	"net/url"
	"strings"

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

const userSelect = "id,displayName,userPrincipalName,mail,jobTitle,department"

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

// SearchUsers searches directory users across display name, mail and UPN.
// The advanced-query endpoint requires ConsistencyLevel: eventual.
func SearchUsers(ctx context.Context, c *Client, query string, limit int) ([]User, error) {
	if limit <= 0 {
		limit = 10
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(query)
	search := fmt.Sprintf(`"displayName:%s" OR "mail:%s" OR "userPrincipalName:%s"`,
		escaped, escaped, escaped)
	q := url.Values{}
	q.Set("$search", search)
	q.Set("$select", userSelect)
	q.Set("$top", fmt.Sprintf("%d", limit))

	var page struct {
		Value []User `json:"value"`
	}
	if err := c.getWithConsistency(ctx, "/users?"+q.Encode(), &page); err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	return page.Value, nil
}
