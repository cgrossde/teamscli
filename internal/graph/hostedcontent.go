package graph

import (
	"context"
	"fmt"
	"mime"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/cgrossde/teamscli/internal/blobcache"
)

// FetchHostedContent downloads a Graph hostedContents image using the Graph
// Bearer token. The URL must be of the form:
//
//	https://graph.microsoft.com/v1.0/chats/<id>/messages/<id>/hostedContents/<b64>/$value
//
// Returns (data, ext, err). ext is the file extension including the dot, or "".
func FetchHostedContent(ctx context.Context, c *Client, imgURL string) ([]byte, string, error) {
	if !strings.HasPrefix(imgURL, "https://graph.microsoft.com/") {
		return nil, "", fmt.Errorf("not a Graph hostedContents URL: %s", imgURL)
	}

	data, err := c.GetRaw(ctx, imgURL)
	if err != nil {
		return nil, "", fmt.Errorf("fetch hostedContents: %w", err)
	}
	if len(data) > blobcache.MaxBytes {
		return nil, "", fmt.Errorf("hostedContents image exceeds %d MB cap", blobcache.MaxBytes/1024/1024)
	}

	// GetRaw doesn't expose the Content-Type header. Derive extension from URL path.
	ext := extFromHostedContentURL(imgURL)
	return data, ext, nil
}

// extFromHostedContentURL tries to derive an extension for a hostedContents URL.
// hostedContents URLs don't have a meaningful path extension, so we return ""
// and let the caller probe the magic bytes or default to .png (most common for
// pasted screenshots).
func extFromHostedContentURL(imgURL string) string {
	u, err := url.Parse(imgURL)
	if err != nil {
		return ""
	}
	if ext := filepath.Ext(u.Path); ext != "" && ext != "/$value" {
		if exts, err2 := mime.ExtensionsByType("image/" + strings.TrimPrefix(ext, ".")); err2 == nil && len(exts) > 0 {
			return ext
		}
	}
	// hostedContents/$value has no extension — default to .png (screenshots are almost always PNG).
	return ".png"
}
