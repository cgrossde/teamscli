package planea

// Plane A PKCE login via Chrome DevTools Protocol (CDP).
//
// The Graph login opens a visible Chrome window with --remote-debugging-port=9223.
// After the user completes Graph auth, we attach to that running Chrome via CDP,
// open a new tab, navigate it to the AAD authorize URL, and wait for the silent
// redirect to https://teams.cloud.microsoft/v2#code=….  The auth code is read
// from location.hash via Runtime.evaluate; the tab is then closed.
//
// No additional Chrome process is spawned.  No chromedp dependency.
// Mirrors the pattern from slackcli/internal/browser/extractor.go.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
)

const (
	cdpPort           = 9223
	cdpStartupTimeout = 15 * time.Second
)

// PlaneALogin performs the Plane A authentication flow using the Chrome window
// already open from the Graph login.  It attaches via CDP on port 9223,
// opens a new tab, and silently captures the auth code from the AAD redirect
// fragment — no second browser prompt, no second Chrome process.
// The returned refresh token is verified against every Plane A scope.
func PlaneALogin(ctx context.Context) (string, error) {
	verifier, challenge, err := graph.GenerateVerifier()
	if err != nil {
		return "", fmt.Errorf("generate Plane A PKCE verifier: %w", err)
	}
	fragment, err := cdpCaptureRedirectFragment(ctx, buildPlaneAAuthorizeURL(ScopeSpaces, challenge))
	if err != nil {
		return "", err
	}
	code, err := parseRedirectFragment(fragment)
	if err != nil {
		return "", err
	}
	return exchangePlaneACode(ctx, code, verifier, ScopeSpaces)
}

// cdpCaptureRedirectFragment attaches to the running Chrome instance via CDP,
// opens a new tab at authURL, and returns the fragment of the redirect to
// planeARedirectURI.
func cdpCaptureRedirectFragment(ctx context.Context, authURL string) (string, error) {
	// Wait for Chrome's CDP port to be ready.
	if err := cdpWaitReady(ctx, cdpPort, cdpStartupTimeout); err != nil {
		return "", fmt.Errorf("Chrome CDP not ready: %w", err)
	}

	// Open a new tab at the authorize URL.
	tabWS, tabID, err := cdpOpenTab(cdpPort, authURL)
	if err != nil {
		return "", fmt.Errorf("open Plane A tab: %w", err)
	}

	// Connect CDP to the new tab.
	conn, err := cdpConnect(tabWS)
	if err != nil {
		return "", fmt.Errorf("connect CDP to Plane A tab: %w", err)
	}
	defer conn.Close()
	defer cdpCloseTab(cdpPort, tabID) //nolint — best-effort

	// Poll until the tab URL starts with the Plane A redirect URI.
	return cdpWaitForRedirect(ctx, conn, planeARedirectURI, 30*time.Second)
}

// cdpWaitReady polls GET /json/version until Chrome answers or timeout expires.
func cdpWaitReady(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("http://127.0.0.1:%d/json/version", port)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		resp, err := http.Get(addr) //nolint:noctx
		if err == nil && resp.StatusCode == 200 {
			resp.Body.Close()
			return nil
		}
		if resp != nil {
			resp.Body.Close()
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for Chrome CDP on port %d", port)
}

type cdpTarget struct {
	ID  string `json:"id"`
	WS  string `json:"webSocketDebuggerUrl"`
	URL string `json:"url"`
}

// cdpOpenTab opens a new Chrome tab at the given URL and returns its WebSocket
// debugger URL and target ID.
func cdpOpenTab(port int, pageURL string) (wsURL, targetID string, err error) {
	req, err := http.NewRequest(http.MethodPut,
		fmt.Sprintf("http://127.0.0.1:%d/json/new?%s", port, url.QueryEscape(pageURL)), nil)
	if err != nil {
		return "", "", fmt.Errorf("build open CDP tab request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("open new CDP tab: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var t cdpTarget
	if err := json.Unmarshal(body, &t); err != nil || t.WS == "" {
		return "", "", fmt.Errorf("parse new CDP tab response: %w (body: %.200s)", err, body)
	}
	return t.WS, t.ID, nil
}

// cdpCloseTab closes a Chrome tab by target ID.
func cdpCloseTab(port int, targetID string) {
	req, _ := http.NewRequest(http.MethodPut,
		fmt.Sprintf("http://127.0.0.1:%d/json/close/%s", port, targetID), nil)
	if req != nil {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}
}

// cdpWaitForRedirect polls window.location.href until it starts with
// redirectPrefix, then returns window.location.hash (without the leading '#').
func cdpWaitForRedirect(ctx context.Context, conn *cdpConn, redirectPrefix string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("timed out waiting for Plane A redirect — SSO session may need refresh (run: teamscli auth reauth)")
		}

		href, err := cdpEval(conn, `window.location.href`)
		if err != nil {
			return "", fmt.Errorf("read location.href: %w", err)
		}
		if strings.HasPrefix(href, redirectPrefix) {
			hash, err := cdpEval(conn, `window.location.hash.slice(1)`)
			if err != nil {
				return "", fmt.Errorf("read location.hash: %w", err)
			}
			return hash, nil
		}

		time.Sleep(200 * time.Millisecond)
	}
}

// cdpEval executes a JS expression via Runtime.evaluate and returns the string result.
func cdpEval(conn *cdpConn, expr string) (string, error) {
	result, err := conn.Send("Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		return "", err
	}
	if s, ok := res.Result.Value.(string); ok {
		return s, nil
	}
	return "", nil
}

// scopeShortName returns a human-readable label for a scope URL.
func scopeShortName(scope string) string {
	switch scope {
	case ScopeIC3:
		return "ic3"
	case ScopeChatSvcAgg:
		return "chatsvcagg"
	case ScopeSpaces:
		return "spaces"
	case ScopePresence:
		return "presence"
	case ScopeSubstrate:
		return "substrate"
	default:
		return scope
	}
}

// ── Minimal CDP WebSocket client ─────────────────────────────────────────────
// Ported from slackcli/internal/browser/extractor.go.

type cdpConn struct {
	conn    net.Conn
	reader  *bufio.Reader
	writeMu sync.Mutex

	idMu   sync.Mutex
	nextID int

	pendingMu sync.Mutex
	pending   map[int]chan json.RawMessage

	closed int32 // atomic
}

func cdpConnect(wsURL string) (*cdpConn, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, fmt.Errorf("invalid CDP WebSocket URL %q: %w", wsURL, err)
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}

	conn, err := net.DialTimeout("tcp", host, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("TCP dial %s: %w", host, err)
	}

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		conn.Close()
		return nil, fmt.Errorf("rand: %w", err)
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	handshake := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		path, u.Host, key,
	)
	if _, err := io.WriteString(conn, handshake); err != nil {
		conn.Close()
		return nil, fmt.Errorf("WebSocket handshake write: %w", err)
	}

	reader := bufio.NewReaderSize(conn, 128*1024)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("WebSocket handshake read: %w", err)
	}
	if !strings.Contains(statusLine, "101") {
		conn.Close()
		return nil, fmt.Errorf("WebSocket upgrade rejected: %s", strings.TrimSpace(statusLine))
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("WebSocket header read: %w", err)
		}
		if line == "\r\n" {
			break
		}
	}

	c := &cdpConn{
		conn:    conn,
		reader:  reader,
		pending: make(map[int]chan json.RawMessage),
	}
	go c.mux()
	return c, nil
}

func (c *cdpConn) Send(method string, params map[string]any) (json.RawMessage, error) {
	if atomic.LoadInt32(&c.closed) != 0 {
		return nil, fmt.Errorf("CDP connection closed")
	}

	c.idMu.Lock()
	c.nextID++
	id := c.nextID
	c.idMu.Unlock()

	ch := make(chan json.RawMessage, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	data, err := json.Marshal(msg)
	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}
	if err := c.writeFrame(data); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}

	payload, ok := <-ch
	if !ok {
		return nil, fmt.Errorf("CDP connection closed while waiting for %s response", method)
	}

	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return nil, err
	}
	if env.Error != nil {
		return nil, fmt.Errorf("CDP error: %s", env.Error.Message)
	}
	return env.Result, nil
}

func (c *cdpConn) Close() {
	_ = c.writeFrame(nil)
	c.conn.Close()
}

func (c *cdpConn) mux() {
	for {
		payload, err := c.readFrame()
		if err != nil {
			atomic.StoreInt32(&c.closed, 1)
			c.pendingMu.Lock()
			for _, ch := range c.pending {
				close(ch)
			}
			c.pending = make(map[int]chan json.RawMessage)
			c.pendingMu.Unlock()
			return
		}

		var envelope struct {
			ID *int `json:"id"`
		}
		if err := json.Unmarshal(payload, &envelope); err != nil {
			continue
		}
		if envelope.ID != nil {
			c.pendingMu.Lock()
			ch, ok := c.pending[*envelope.ID]
			if ok {
				delete(c.pending, *envelope.ID)
			}
			c.pendingMu.Unlock()
			if ok {
				ch <- payload
			}
		}
	}
}

func (c *cdpConn) writeFrame(data []byte) error {
	opcode := byte(0x01)
	if data == nil {
		opcode = 0x08
		data = []byte{}
	}

	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}

	n := len(data)
	header := []byte{0x80 | opcode, 0x80}
	switch {
	case n < 126:
		header[1] |= byte(n)
	case n < 65536:
		header[1] |= 126
		header = append(header, byte(n>>8), byte(n))
	default:
		header[1] |= 127
		header = append(header,
			byte(n>>56), byte(n>>48), byte(n>>40), byte(n>>32),
			byte(n>>24), byte(n>>16), byte(n>>8), byte(n),
		)
	}
	header = append(header, mask[:]...)

	masked := make([]byte, n)
	for i, b := range data {
		masked[i] = b ^ mask[i%4]
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.conn.Write(header); err != nil {
		return err
	}
	if n > 0 {
		_, err := c.conn.Write(masked)
		return err
	}
	return nil
}

func (c *cdpConn) readFrame() ([]byte, error) {
	b0, err := c.reader.ReadByte()
	if err != nil {
		return nil, err
	}
	opcode := b0 & 0x0F
	if opcode == 0x08 {
		return nil, io.EOF
	}

	b1, err := c.reader.ReadByte()
	if err != nil {
		return nil, err
	}
	masked := (b1 & 0x80) != 0
	payLen := uint64(b1 & 0x7F)
	switch payLen {
	case 126:
		var buf [2]byte
		if _, err = io.ReadFull(c.reader, buf[:]); err != nil {
			return nil, err
		}
		payLen = uint64(buf[0])<<8 | uint64(buf[1])
	case 127:
		var buf [8]byte
		if _, err = io.ReadFull(c.reader, buf[:]); err != nil {
			return nil, err
		}
		payLen = uint64(buf[0])<<56 | uint64(buf[1])<<48 |
			uint64(buf[2])<<40 | uint64(buf[3])<<32 |
			uint64(buf[4])<<24 | uint64(buf[5])<<16 |
			uint64(buf[6])<<8 | uint64(buf[7])
	}

	var maskKey [4]byte
	if masked {
		if _, err = io.ReadFull(c.reader, maskKey[:]); err != nil {
			return nil, err
		}
	}

	payload := make([]byte, payLen)
	if _, err = io.ReadFull(c.reader, payload); err != nil {
		return nil, err
	}
	if masked {
		for i, b := range payload {
			payload[i] = b ^ maskKey[i%4]
		}
	}
	return payload, nil
}
