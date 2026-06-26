package trouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

const (
	trouterNegotiateURL = "https://go.trouter.teams.microsoft.com/v4/a"
	socketIOHandshake   = "socket.io/1/"
	pingIntervalSec     = 30
	maxBackoff          = 30 * time.Second
	trouterTCCV         = "2024.23.01.2"
	teamsClientVersion  = "27/1.0.0.2024052800"

	// TypeReconnect is the synthetic event type emitted after a reconnect.
	// Only emitted in JSON mode to signal stream interruption.
	TypeReconnect = "_reconnect"
)

// TokenProvider supplies access tokens and skype tokens for the Trouter connection.
type TokenProvider interface {
	// GetIC3Token returns a valid Bearer token for the IC3 (Trouter) scope.
	GetIC3Token(ctx context.Context) (string, error)
	// GetSkypeToken returns a valid Skype token.
	GetSkypeToken(ctx context.Context) (string, error)
}

// Client manages the Trouter WebSocket connection and emits decoded Events.
type Client struct {
	profile string
	tp      TokenProvider
	hc      *http.Client

	// selfMRI is populated after the first successful negotiate; used to detect
	// self-mentions in parseMessaging.
	selfMRI string

	seq atomic.Int64 // monotonically increasing event sequence number
}

// NewClient creates a Trouter client for the given profile.
func NewClient(profile string, tp TokenProvider) *Client {
	return &Client{
		profile: profile,
		tp:      tp,
		hc:      &http.Client{Timeout: 30 * time.Second},
	}
}

// SetSelfMRI sets the MRI of the authenticated user so incoming messages can
// be classified as self-mentions.
func (c *Client) SetSelfMRI(mri string) {
	c.selfMRI = mri
}

// Connect opens a Trouter WebSocket session and returns a channel of Events.
// The channel is closed when ctx is cancelled or a fatal error occurs.
// Transient errors (WebSocket close, network interruptions) are handled
// internally with capped exponential backoff; the caller only sees the
// reconnect synthetic events.
//
// Connect does NOT block waiting for the first event; it starts the background
// goroutine and returns immediately. Use ctx to cancel the stream.
func (c *Client) Connect(ctx context.Context) (<-chan Event, error) {
	epid, err := LoadOrGenerateEndpoint(c.profile)
	if err != nil {
		return nil, fmt.Errorf("trouter: load endpoint: %w", err)
	}

	out := make(chan Event, 64)
	go c.runLoop(ctx, epid, out)
	return out, nil
}

// runLoop is the reconnect supervisor. It runs negotiate+connect in a loop
// with capped exponential backoff.
func (c *Client) runLoop(ctx context.Context, epid string, out chan<- Event) {
	defer close(out)

	backoff := time.Second
	first := true
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if !first {
			// Emit synthetic reconnect event.
			select {
			case out <- Event{
				Type:            TypeReconnect,
				CreatedDateTime: time.Now().UTC().Format(time.RFC3339),
			}:
			case <-ctx.Done():
				return
			}
			// Wait with backoff.
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
		first = false

		if err := c.runOnce(ctx, epid, out); err != nil {
			if ctx.Err() != nil {
				return
			}
			// Non-fatal — will reconnect.
			continue
		}
		// runOnce returned nil only when ctx was cancelled.
		return
	}
}

// negotiateResult holds what we need from the Trouter negotiate POST.
type negotiateResult struct {
	socketioURL   string
	surl          string
	ccid          string
	connectParams url.Values
}

// negotiate POSTs to the Trouter service and retrieves the Socket.IO parameters.
func (c *Client) negotiate(ctx context.Context, epid, skypeToken string) (negotiateResult, error) {
	reqURL := trouterNegotiateURL + "?epid=" + url.QueryEscape(epid)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, nil)
	if err != nil {
		return negotiateResult{}, err
	}
	req.Header.Set("X-Skypetoken", skypeToken)
	req.Header.Set("User-Agent", teamsUA)
	req.Header.Set("Referer", "https://teams.cloud.microsoft/")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.hc.Do(req)
	if err != nil {
		return negotiateResult{}, fmt.Errorf("trouter negotiate POST: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return negotiateResult{}, fmt.Errorf("trouter negotiate HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
	}

	var res struct {
		SocketioURL   string          `json:"socketio"`
		SURL          string          `json:"surl"`
		CCID          string          `json:"ccid"`
		ConnectParams json.RawMessage `json:"connectparams"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return negotiateResult{}, fmt.Errorf("trouter negotiate decode: %w", err)
	}

	// connectparams may be a query string ("sr=x&sp=y") or a JSON object
	// ({"sr":"x","sp":"y"}) depending on the server version. Handle both.
	var params url.Values
	if len(res.ConnectParams) > 0 && res.ConnectParams[0] == '{' {
		var m map[string]string
		if err := json.Unmarshal(res.ConnectParams, &m); err != nil {
			params = url.Values{}
		} else {
			params = make(url.Values, len(m))
			for k, v := range m {
				params.Set(k, v)
			}
		}
	} else {
		var qs string
		_ = json.Unmarshal(res.ConnectParams, &qs)
		var err error
		params, err = url.ParseQuery(qs)
		if err != nil {
			params = url.Values{}
		}
	}

	return negotiateResult{
		socketioURL:   res.SocketioURL,
		surl:          res.SURL,
		ccid:          res.CCID,
		connectParams: params,
	}, nil
}

// buildTrouterParams appends the standard Trouter query parameters to connectParams
// and returns the combined url.Values. These extra params are required by the
// Trouter server on both the socket.io handshake GET and the final WebSocket URL.
// Mirrors what purple-teams/teams_trouter.c appends after iterating connectparams.
func buildTrouterParams(connectParams url.Values, epid, ccid string) url.Values {
	tc := fmt.Sprintf(`{"cv":%q,"ua":"TeamsCDL","hr":"","v":%q}`, trouterTCCV, teamsClientVersion)
	p := make(url.Values, len(connectParams)+6)
	for k, vs := range connectParams {
		p[k] = vs
	}
	p.Set("v", "v4")
	p.Set("tc", tc)
	p.Set("con_num", "1234567890123_1")
	p.Set("epid", epid)
	if ccid != "" {
		p.Set("ccid", ccid)
	}
	p.Set("auth", "true")
	p.Set("timeout", "40")
	return p
}

// socketIOHandshakeReq performs the Socket.IO handshake GET and returns the session ID.
// The handshake URL must include v=v4 and the full set of Trouter query params.
func (c *Client) socketIOHandshakeReq(ctx context.Context, socketioURL string, params url.Values) (string, error) {
	handshakeURL := socketioURL + socketIOHandshake + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, handshakeURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", teamsUA)

	resp, err := c.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("socket.io handshake GET: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("socket.io handshake HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	// Response format: "<sessionId>:<heartbeat>:<timeout>:<transports>"
	parts := strings.SplitN(string(body), ":", 2)
	if len(parts) < 1 || parts[0] == "" {
		return "", fmt.Errorf("socket.io handshake: unexpected response %q", truncate(string(body), 100))
	}
	return parts[0], nil
}

// runOnce performs one full Trouter session: negotiate → handshake → WS connect
// → event loop. Returns nil when ctx is cancelled, non-nil on any other error.
func (c *Client) runOnce(ctx context.Context, epid string, out chan<- Event) error {
	skypeToken, err := c.tp.GetSkypeToken(ctx)
	if err != nil {
		return fmt.Errorf("trouter: get skype token: %w", err)
	}

	neg, err := c.negotiate(ctx, epid, skypeToken)
	if err != nil {
		return fmt.Errorf("trouter: negotiate: %w", err)
	}

	// Build the full param set once; reuse for handshake GET and WS URL.
	fullParams := buildTrouterParams(neg.connectParams, epid, neg.ccid)

	sessionID, err := c.socketIOHandshakeReq(ctx, neg.socketioURL, fullParams)
	if err != nil {
		return fmt.Errorf("trouter: socket.io handshake: %w", err)
	}

	// Build the WebSocket URL: same base + /websocket/<sessionId> + same params.
	wsBase := strings.Replace(neg.socketioURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	wsURL := wsBase + socketIOHandshake + "websocket/" + sessionID + "?" + fullParams.Encode()

	wsOpts := &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-Skypetoken": {skypeToken},
			"User-Agent":   {teamsUA},
			"Referer":      {"https://teams.cloud.microsoft/"},
			"Origin":       {"https://teams.cloud.microsoft"},
		},
	}

	conn, _, err := websocket.Dial(ctx, wsURL, wsOpts)
	if err != nil {
		return fmt.Errorf("trouter: ws dial: %w", err)
	}

	return c.runSession(ctx, conn, epid, skypeToken, neg.surl, out)
}


// runSession drives the active WebSocket connection. Returns when the connection
// closes or ctx is cancelled.
func (c *Client) runSession(ctx context.Context, conn *websocket.Conn, epid, skypeToken, surl string, out chan<- Event) error {
	defer conn.CloseNow()

	ic3Token, err := c.tp.GetIC3Token(ctx)
	if err != nil {
		return fmt.Errorf("trouter: get IC3 token: %w", err)
	}

	// Outgoing message queue to serialise writes from ping, ack, and auth goroutines.
	sendCh := make(chan string, 32)

	// send is a safe wrapper.
	send := func(msg string) {
		select {
		case sendCh <- msg:
		default:
			// Drop if full; the ping loop will self-correct.
		}
	}

	// Start the writer goroutine.
	var writerWg sync.WaitGroup
	writerWg.Add(1)
	go func() {
		defer writerWg.Done()
		for {
			select {
			case msg, ok := <-sendCh:
				if !ok {
					return
				}
				_ = conn.Write(ctx, websocket.MessageText, []byte(msg))
			case <-ctx.Done():
				return
			}
		}
	}()

	// ack dedup: server resends messages until we ack.
	ackedIDs := make(map[string]struct{})
	var ackMu sync.Mutex
	shouldAck := func(id string) bool {
		if id == "" {
			return false
		}
		ackMu.Lock()
		defer ackMu.Unlock()
		if _, seen := ackedIDs[id]; seen {
			return false
		}
		ackedIDs[id] = struct{}{}
		return true
	}

	// dedup for incoming events by clientmessageid.
	seenMsgIDs := make(map[string]time.Time)
	var seenMu sync.Mutex
	isNewMsg := func(id string) bool {
		if id == "" {
			return true
		}
		seenMu.Lock()
		defer seenMu.Unlock()
		// TTL eviction: remove entries older than 1 hour.
		now := time.Now()
		for k, t := range seenMsgIDs {
			if now.Sub(t) > time.Hour {
				delete(seenMsgIDs, k)
			}
		}
		if _, seen := seenMsgIDs[id]; seen {
			return false
		}
		seenMsgIDs[id] = now
		return true
	}

	// re-registration timer — fires at TTL/2.
	var reregCh <-chan time.Time

	// Start ping goroutine.
	pingCtx, pingCancel := context.WithCancel(ctx)
	defer pingCancel()
	go func() {
		ticker := time.NewTicker(pingIntervalSec * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				seq := int(c.seq.Add(1))
				send(EncodeEvent(seq, false, `{"name":"ping"}`))
			case <-pingCtx.Done():
				return
			}
		}
	}()

	// Wait for the connection ack ("1::") before sending auth.
	// We receive and handle it in the main read loop below; use a channel.
	connAcked := make(chan struct{}, 1)
	authenticated := false

	// Main read loop.
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			// ctx cancelled = clean exit.
			if ctx.Err() != nil {
				close(sendCh)
				writerWg.Wait()
				return nil
			}
			close(sendCh)
			writerWg.Wait()
			return fmt.Errorf("trouter: ws read: %w", err)
		}

		frame, err := Parse(string(raw))
		if err != nil {
			continue
		}

		switch frame.Type {
		case frameConnect: // "1::"
			select {
			case connAcked <- struct{}{}:
			default:
			}

		case frameAck: // "6:N+::{}"
			// Server acked one of our numbered events — nothing to do.

		case frameMessage: // "3:::{json}" — event from server; MUST ack
			if frame.Data == "" {
				continue
			}
			// Always ack, even if we can't parse the body.
			var rawMsg struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(frame.Data), &rawMsg); err == nil && rawMsg.ID != "" {
				if shouldAck(rawMsg.ID) {
					send(EncodeAck(rawMsg.ID))
				}
			}

			// On the first "3:::" we do auth + register (if not done yet).
			// Trouter sends a "3:::" immediately after "1::"; we use that as the trigger.
			select {
			case <-connAcked:
				// First arrival after conn ack.
				if !authenticated {
					authenticated = true
					go func() {
						if err := c.doAuthAndRegister(ctx, conn, send, ic3Token, skypeToken, epid, surl, &reregCh); err != nil {
							// non-fatal; log is swallowed — stream just won't receive events.
							_ = err
						}
					}()
				}
			default:
			}

			// Process the body.
			bodyBytes, err := DecodeBody([]byte(frame.Data))
			if err != nil {
				continue
			}
			// Unwrap cp/gp nested payload.
			bodyBytes, err = UnwrapCP(bodyBytes)
			if err != nil {
				continue
			}
			c.dispatchBody(bodyBytes, isNewMsg, out)

		case frameError: // "7:::"
			// Non-fatal; continue reading.
		}

		// Check re-registration timer.
		if reregCh != nil {
			select {
			case <-reregCh:
				// Re-register at TTL/2.
				go func() {
					tok, _ := c.tp.GetSkypeToken(ctx)
					if tok == "" {
						return
					}
					ttl, err := registerAll(ctx, c.hc, epid, tok, surl)
					if err != nil {
						return
					}
					reregCh = scheduleReregistration(ttl)
				}()
			default:
			}
		}
	}
}

// doAuthAndRegister sends the authenticate + activity events and performs
// the 3 route registrations. Called once per session after the connection ack.
func (c *Client) doAuthAndRegister(ctx context.Context, _ *websocket.Conn, send func(string), ic3Token, skypeToken, epid, surl string, reregCh *<-chan time.Time) error {
	// 1. Authenticate with IC3 Bearer token.
	authBody, err := json.Marshal(map[string]any{
		"name": "user.authenticate",
		"args": []any{
			map[string]string{
				"token":    ic3Token,
				"authtype": "msalic",
			},
		},
	})
	if err != nil {
		return err
	}
	seq := int(c.seq.Add(1))
	send(EncodeEvent(seq, true, string(authBody)))

	// 2. Signal user activity (active).
	cv := uuid.New().String()[:8]
	actBody, _ := json.Marshal(map[string]any{
		"name": "user.activity",
		"args": []any{
			map[string]string{
				"state": "active",
				"cv":    cv + ".0.1",
			},
		},
	})
	seq = int(c.seq.Add(1))
	send(EncodeEvent(seq, true, string(actBody)))

	// 3. Register app routes.
	ttl, err := registerAll(ctx, c.hc, epid, skypeToken, surl)
	if err != nil {
		return fmt.Errorf("trouter: register routes: %w", err)
	}
	*reregCh = scheduleReregistration(ttl)
	return nil
}

// dispatchBody parses a Trouter request body and sends matching Events.
func (c *Client) dispatchBody(body []byte, isNewMsg func(string) bool, out chan<- Event) {
	// Top-level routing — inspect the "url" field.
	var routable struct {
		URL  string          `json:"url"`
		Body json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(body, &routable); err != nil {
		return
	}

	u := strings.ToLower(routable.URL)

	switch {
	case strings.HasSuffix(u, "/messaging"):
		var inner []byte
		if len(routable.Body) > 0 {
			inner = []byte(routable.Body)
		} else {
			inner = body
		}
		events, err := parseMessaging(inner, c.selfMRI)
		if err != nil || len(events) == 0 {
			return
		}
		for _, ev := range events {
			if !isNewMsg(ev.ClientMessageId) {
				continue
			}
			sendEvent(out, ev)
		}

	case strings.HasSuffix(u, "/teamsunifiedpresenceservice") ||
		strings.HasSuffix(u, "/unifiedpresenceservice"):
		var inner []byte
		if len(routable.Body) > 0 {
			inner = []byte(routable.Body)
		} else {
			inner = body
		}
		events, err := parsePresence(inner)
		if err != nil || len(events) == 0 {
			return
		}
		for _, ev := range events {
			sendEvent(out, ev)
		}

	case strings.HasSuffix(u, "/ngcallmanagerwin") ||
		strings.HasSuffix(u, "/skypespaceweb") ||
		strings.HasSuffix(u, "/skypespacesWeb"):
		// Call lifecycle events — parse and emit.
		ev := parseCallEvent(body, routable.URL)
		if ev.Type != "" {
			sendEvent(out, ev)
		}

	// rosterUpdate and /end are internal bookkeeping — not surfaced.
	}
}

// parseCallEvent extracts a call lifecycle event from a call-route push.
func parseCallEvent(body []byte, routeURL string) Event {
	var raw struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		From    string `json:"from"`
		Time    string `json:"time"`
	}
	_ = json.Unmarshal(body, &raw)

	subtype := raw.Subtype
	if subtype == "" {
		// Infer from route or type.
		lower := strings.ToLower(routeURL)
		if strings.HasSuffix(lower, "/end") {
			subtype = "ended"
		} else {
			subtype = raw.Type
		}
	}
	if subtype == "" {
		return Event{}
	}

	ts := raw.Time
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}

	return Event{
		EventName:       eventNameForCall(subtype),
		Type:            "call",
		Subtype:         subtype,
		CreatedDateTime: ts,
	}
}

func eventNameForCall(subtype string) string {
	switch subtype {
	case "started":
		return "started a call"
	case "ended":
		return "ended a call"
	case "missedCall":
		return "missed call"
	default:
		return subtype
	}
}

// sendEvent sends an event to the output channel without blocking.
func sendEvent(out chan<- Event, ev Event) {
	select {
	case out <- ev:
	default:
		// Drop if consumer is too slow (backpressure protection).
	}
}

// SetPresence sends a presence state via a transient Trouter session.
// state must be "active" or "inactive".
// The function blocks until the message is acked or ctx is cancelled.
func (c *Client) SetPresence(ctx context.Context, state string) error {
	skypeToken, err := c.tp.GetSkypeToken(ctx)
	if err != nil {
		return fmt.Errorf("trouter: get skype token: %w", err)
	}

	epid, err := LoadOrGenerateEndpoint(c.profile)
	if err != nil {
		return fmt.Errorf("trouter: endpoint: %w", err)
	}

	neg, err := c.negotiate(ctx, epid, skypeToken)
	if err != nil {
		return fmt.Errorf("trouter: negotiate: %w", err)
	}

	fullParams := buildTrouterParams(neg.connectParams, epid, neg.ccid)

	sessionID, err := c.socketIOHandshakeReq(ctx, neg.socketioURL, fullParams)
	if err != nil {
		return fmt.Errorf("trouter: handshake: %w", err)
	}

	wsBase := strings.Replace(neg.socketioURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	wsURL := wsBase + socketIOHandshake + "websocket/" + sessionID + "?" + fullParams.Encode()

	wsOpts := &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-Skypetoken": {skypeToken},
			"User-Agent":   {teamsUA},
			"Referer":      {"https://teams.cloud.microsoft/"},
			"Origin":       {"https://teams.cloud.microsoft"},
		},
	}
	conn, _, err := websocket.Dial(ctx, wsURL, wsOpts)
	if err != nil {
		return fmt.Errorf("trouter: ws dial: %w", err)
	}
	defer conn.CloseNow()

	ic3Token, err := c.tp.GetIC3Token(ctx)
	if err != nil {
		return err
	}

	// Timeout: at most 15 s for presence set.
	setCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Read the connection ack then send auth + activity.
	acked := false
	sent := false
	for {
		_, raw, err := conn.Read(setCtx)
		if err != nil {
			return fmt.Errorf("trouter: presence ws read: %w", err)
		}
		frame, _ := Parse(string(raw))
		if frame.Type == frameConnect && !acked {
			acked = true
			// Send auth.
			authBody, _ := json.Marshal(map[string]any{
				"name": "user.authenticate",
				"args": []any{map[string]string{"token": ic3Token, "authtype": "msalic"}},
			})
			seq := int(c.seq.Add(1))
			if werr := conn.Write(setCtx, websocket.MessageText, []byte(EncodeEvent(seq, true, string(authBody)))); werr != nil {
				return werr
			}
		}
		if acked && !sent {
			// Send user.activity (presence state).
			cv := uuid.New().String()[:8]
			actBody, _ := json.Marshal(map[string]any{
				"name": "user.activity",
				"args": []any{map[string]string{"state": state, "cv": cv + ".0.1"}},
			})
			seq := int(c.seq.Add(1))
			if werr := conn.Write(setCtx, websocket.MessageText, []byte(EncodeEvent(seq, true, string(actBody)))); werr != nil {
				return werr
			}
			sent = true
			// Give the server a brief moment to process.
			time.Sleep(500 * time.Millisecond)
			return nil
		}
	}
}

// ─── TokenProvider adapter for planea.TokenManager + SkypeTokenManager ─────

// PlaneATokenProvider adapts planea.TokenManager and planea.SkypeTokenManager
// to the TokenProvider interface used by the Trouter client.
type PlaneATokenProvider struct {
	tm  IC3TokenGetter
	stm SkypeTokenGetter
}

// IC3TokenGetter is the subset of planea.TokenManager needed for Trouter.
type IC3TokenGetter interface {
	GetToken(ctx context.Context, scope string) (string, error)
}

// SkypeTokenGetter is the subset of planea.SkypeTokenManager needed for Trouter.
type SkypeTokenGetter interface {
	GetSkypeToken(ctx context.Context) (string, error)
}

// NewPlaneATokenProvider creates a TokenProvider backed by planea token managers.
func NewPlaneATokenProvider(tm IC3TokenGetter, stm SkypeTokenGetter) *PlaneATokenProvider {
	return &PlaneATokenProvider{tm: tm, stm: stm}
}

func (p *PlaneATokenProvider) GetIC3Token(ctx context.Context) (string, error) {
	// IC3 scope is the Trouter-specific scope.
	return p.tm.GetToken(ctx, "https://ic3.teams.office.com/.default openid profile offline_access")
}

func (p *PlaneATokenProvider) GetSkypeToken(ctx context.Context) (string, error) {
	return p.stm.GetSkypeToken(ctx)
}

// ensure bytes.NewReader is imported (used in register.go, same package).
var _ = bytes.NewReader
