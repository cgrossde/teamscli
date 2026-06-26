package trouter

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// DecodeBody decodes a Trouter request body.
// Trouter sends many event bodies as gzip+base64 strings.
// When the body is a plain JSON object, it is returned as-is.
// When the body is a base64 string (no leading '{'), it is decoded and
// gunzipped to produce the real JSON bytes.
func DecodeBody(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	// Plain JSON objects start with '{'; arrays with '['.
	if raw[0] == '{' || raw[0] == '[' {
		return raw, nil
	}
	// Strip surrounding quotes if present (the body may be a JSON string value).
	s := strings.TrimSpace(string(raw))
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	return gunzipBase64(s)
}

// gunzipBase64 decodes a base64-encoded gzip payload.
func gunzipBase64(s string) ([]byte, error) {
	compressed, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		// Try URL-safe encoding variant.
		compressed, err = base64.URLEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("trouter/decode: base64: %w", err)
		}
	}
	return gunzip(compressed)
}

// gunzip decompresses a gzip payload.
func gunzip(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("trouter/decode: gzip reader: %w", err)
	}
	defer r.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("trouter/decode: gzip read: %w", err)
	}
	return out, nil
}

// cpWrapper is the shape of a Trouter message that carries a nested,
// gzip+base64-encoded "cp" payload (chatsvc push inner envelope).
type cpWrapper struct {
	CP string `json:"cp"`
	GP string `json:"gp"` // alternative field name in some paths
}

// UnwrapCP unpacks the inner chatsvc payload from a Trouter message body.
// Many messaging events arrive as {"cp":"<base64gzip>"} or {"gp":"…"}.
// If neither field is present the original body is returned as-is.
func UnwrapCP(body []byte) ([]byte, error) {
	var w cpWrapper
	if err := json.Unmarshal(body, &w); err != nil {
		// Not a JSON object — return as-is.
		return body, nil
	}
	if w.CP != "" {
		inner, err := gunzipBase64(w.CP)
		if err != nil {
			return nil, fmt.Errorf("trouter/decode: unwrap cp: %w", err)
		}
		return inner, nil
	}
	if w.GP != "" {
		inner, err := gunzipBase64(w.GP)
		if err != nil {
			return nil, fmt.Errorf("trouter/decode: unwrap gp: %w", err)
		}
		return inner, nil
	}
	return body, nil
}

// GzipBase64Encode compresses data with gzip and encodes with base64.
// Used in tests only — not needed at runtime.
func GzipBase64Encode(data []byte) (string, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
