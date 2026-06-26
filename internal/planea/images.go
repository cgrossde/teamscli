package planea

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/cgrossde/teamscli/internal/blobcache"
)

// reInlineImg matches <img> tags whose src points at:
//   - the Teams ASM object store (api.asm.skype.com / *.asm.skype.com)
//   - the Graph hostedContents proxy (graph.microsoft.com/.../hostedContents/.../$value)
var reInlineImg = regexp.MustCompile(`(?i)<img\b[^>]*\bsrc="(https://(?:[^"]*\bapi\.asm\.skype\.com/v1/objects/[A-Za-z0-9._-]+/views/[A-Za-z0-9._-]+|graph\.microsoft\.com/v1\.0/[^"]*/hostedContents/[A-Za-z0-9+/=]+/\$value)[^"]*)"[^>]*>`)

// IsHostedContent reports whether the URL is a Graph hostedContents proxy URL
// rather than a direct api.asm.skype.com URL.
func IsHostedContent(imgURL string) bool {
	return strings.Contains(imgURL, "graph.microsoft.com") && strings.Contains(imgURL, "/hostedContents/")
}

// HostedContentObjectID extracts the stable ASM object ID from a Graph
// hostedContents URL by base64-decoding the hostedContents ID segment.
// Returns "" on any parse failure.
func HostedContentObjectID(imgURL string) string {
	const marker = "/hostedContents/"
	idx := strings.Index(imgURL, marker)
	if idx < 0 {
		return ""
	}
	rest := imgURL[idx+len(marker):]
	// Strip trailing /$value
	if i := strings.Index(rest, "/"); i >= 0 {
		rest = rest[:i]
	}
	// Pad and decode base64.
	padded := rest
	switch len(padded) % 4 {
	case 2:
		padded += "=="
	case 3:
		padded += "="
	}
	decoded, err := base64.StdEncoding.DecodeString(padded)
	if err != nil {
		// Try URL-safe variant.
		decoded, err = base64.URLEncoding.DecodeString(padded)
		if err != nil {
			return ""
		}
	}
	// decoded form: "id=x_<objID>,type=1,url=https://..."
	// Extract the url= field to get the asm URL, then parse object ID from it.
	s := string(decoded)
	const urlMarker = ",url=https://"
	if ui := strings.Index(s, urlMarker); ui >= 0 {
		asmURL := "https://" + s[ui+len(urlMarker):]
		return InlineImageObjectID(asmURL)
	}
	// Fallback: extract id= field directly.
	const idMarker = "id=x_"
	if ii := strings.Index(s, idMarker); ii >= 0 {
		rest2 := s[ii+len(idMarker):]
		if ci := strings.IndexByte(rest2, ','); ci >= 0 {
			return rest2[:ci]
		}
		return rest2
	}
	return ""
}

// ExtractInlineImageURLs returns all unique ASM image URLs found in htmlBody.
// Only URLs from api.asm.skype.com are returned; other <img> tags are ignored.
func ExtractInlineImageURLs(htmlBody string) []string {
	matches := reInlineImg.FindAllStringSubmatch(htmlBody, -1)
	seen := make(map[string]struct{}, len(matches))
	var out []string
	for _, m := range matches {
		u := m[1]
		if _, ok := seen[u]; !ok {
			seen[u] = struct{}{}
			out = append(out, u)
		}
	}
	return out
}

// InlineImageObjectID extracts the stable ASM object ID from an image URL.
// Handles both direct api.asm.skype.com URLs and Graph hostedContents proxy URLs.
// Returns "" when the URL does not match either pattern.
func InlineImageObjectID(imgURL string) string {
	if IsHostedContent(imgURL) {
		return HostedContentObjectID(imgURL)
	}
	const marker = "/v1/objects/"
	idx := strings.Index(imgURL, marker)
	if idx < 0 {
		return ""
	}
	rest := imgURL[idx+len(marker):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[:i]
	}
	return rest
}

// RewriteInlineImageTags replaces each matched ASM <img> tag with the
// corresponding value from replacements. Tags whose URL is not in replacements
// are left unchanged.
func RewriteInlineImageTags(htmlBody string, replacements map[string]string) string {
	return reInlineImg.ReplaceAllStringFunc(htmlBody, func(tag string) string {
		sub := reInlineImg.FindStringSubmatch(tag)
		if sub == nil {
			return tag
		}
		u := sub[1]
		if repl, ok := replacements[u]; ok {
			return repl
		}
		return tag
	})
}

// contentTypeToExt maps a MIME type to the preferred file extension.
func contentTypeToExt(ct string) string {
	switch strings.ToLower(strings.TrimSpace(ct)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}

// FetchInlineImage downloads an ASM inline image using the skypetoken auth header.
// Returns (data, ext, err) where ext is the file extension including the dot, or "".
func FetchInlineImage(ctx context.Context, stm *SkypeTokenManager, imgURL string) ([]byte, string, error) {
	tok, err := stm.GetSkypeToken(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("get skypetoken for inline image: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build inline image request: %w", err)
	}
	// Note: header name is "Authentication" (not "Authorization") — Teams API quirk.
	req.Header.Set("Authentication", "skypetoken="+tok)
	req.Header.Set("User-Agent", "teamscli")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("GET inline image: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, "", &HTTPError{StatusCode: resp.StatusCode, Body: string(snippet)}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(blobcache.MaxBytes)+1))
	if err != nil {
		return nil, "", fmt.Errorf("read inline image body: %w", err)
	}
	if len(data) > blobcache.MaxBytes {
		return nil, "", fmt.Errorf("inline image exceeds %d MB cap", blobcache.MaxBytes/1024/1024)
	}

	ct := resp.Header.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ext := contentTypeToExt(strings.TrimSpace(ct))

	return data, ext, nil
}
