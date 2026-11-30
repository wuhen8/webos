// Package rpc is the JSON-RPC 2.0 client of the WebOS backend.
//
// The backend serves one WebSocket at /api/ws. The first message authenticates
// the connection with a JWT; after that every request is a JSON-RPC 2.0 call
// and every server push is a notification. Binary transfers (upload and
// download) stay on HTTP.
package rpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Error is a JSON-RPC error returned by the server.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// ErrNotConnected is returned by calls made while the socket is down.
var ErrNotConnected = errors.New("not connected")

// Codes from the backend protocol.
const (
	CodeServerError   = -32000
	CodeUnauthorized  = -32001
	CodePermDenied    = -32002
	CodePasswordReq   = 4010
	CodePasswordWrong = 4011
)

type request struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
	ID      string `json:"id,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result"`
	Error   *Error          `json:"error"`
	ID      string          `json:"id"`
}

type notification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// Client is a reconnecting JSON-RPC connection to one WebOS server.
type Client struct {
	url   string
	token string

	mu      sync.Mutex
	conn    *websocket.Conn
	writeMu sync.Mutex

	nextID   atomic.Uint64
	pending  map[string]chan response
	handlers map[string][]func(json.RawMessage)

	// connection state, guarded by stateMu
	stateMu     sync.RWMutex
	connected   bool
	authorized  bool
	username    string
	connID      string
	lastErr     error
	manualClose bool

	// subscriptions to re-send after a reconnect: channel -> interval ms
	subsMu sync.Mutex
	subs   map[string]int

	// callbacks, set before Connect
	OnState       func(State)
	OnNotification func(method string, params json.RawMessage)

	done chan struct{}
}

// State describes the connection, for the UI.
type State struct {
	Connected  bool
	Authorized bool
	Username   string
	ConnID     string
	Err        error
}

// New creates a client for a server base URL such as "http://host:8080" or
// "https://host". The token is the JWT from the login endpoint.
func New(baseURL, token string) *Client {
	c := &Client{
		url:      wsURL(baseURL),
		token:    token,
		pending:  map[string]chan response{},
		handlers: map[string][]func(json.RawMessage){},
		subs:     map[string]int{},
		done:     make(chan struct{}),
	}
	return c
}

func wsURL(base string) string {
	u := base
	if len(u) >= 7 && u[:7] == "http://" {
		u = "ws://" + u[7:]
	} else if len(u) >= 8 && u[:8] == "https://" {
		u = "wss://" + u[8:]
	}
	return u + "/api/ws"
}

// ConnID returns the server-side connection id assigned at authentication.
func (c *Client) ConnID() string {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.connID
}

// Username returns the authenticated user name.
func (c *Client) Username() string {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.username
}

// State returns the current connection state.
func (c *Client) State() State {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return State{Connected: c.connected, Authorized: c.authorized, Username: c.username, ConnID: c.connID, Err: c.lastErr}
}

// On registers a handler for a server notification method. Notifications of
// that method are delivered on the socket's read goroutine, so handlers should
// hand work to another goroutine when it may block.
func (c *Client) On(method string, fn func(json.RawMessage)) {
	c.mu.Lock()
	c.handlers[method] = append(c.handlers[method], fn)
	c.mu.Unlock()
}

// Connect starts the connection loop in the background and returns at once.
func (c *Client) Connect() {
	c.mu.Lock()
	c.manualClose = false
	c.mu.Unlock()
	go c.loop()
}

// Close stops the connection and fails every pending call.
func (c *Client) Close() {
	c.mu.Lock()
	if c.manualClose {
		c.mu.Unlock()
		return
	}
	c.manualClose = true
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()

	if conn != nil {
		conn.Close()
	}
	c.failPending(ErrNotConnected)
	c.setState(false, false, nil)
}

func (c *Client) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.manualClose
}

func (c *Client) loop() {
	delay := time.Second
	for {
		if c.isClosed() {
			return
		}
		err := c.runOnce()
		if c.isClosed() {
			return
		}
		c.setState(false, false, err)
		time.Sleep(delay)
		if delay < 15*time.Second {
			delay *= 2
		}
		if err == nil {
			delay = time.Second
		}
	}
}

func (c *Client) runOnce() error {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.Dial(c.url, nil)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.manualClose {
		c.mu.Unlock()
		conn.Close()
		return nil
	}
	c.conn = conn
	c.mu.Unlock()

	// First message authenticates the socket.
	auth := map[string]any{
		"jsonrpc": "2.0",
		"method":  "auth",
		"params":  map[string]string{"token": c.token},
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteJSON(auth); err != nil {
		conn.Close()
		return err
	}

	conn.SetReadLimit(32 << 20)
	first := true

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			conn.Close()
			c.mu.Lock()
			if c.conn == conn {
				c.conn = nil
			}
			c.mu.Unlock()
			c.failPending(ErrNotConnected)
			c.setState(false, false, err)
			return err
		}

		var probe struct {
			Method string          `json:"method"`
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *Error          `json:"error"`
		}
		if json.Unmarshal(data, &probe) != nil {
			continue
		}

		// Authentication reply: a notification named "auth" before any request.
		if probe.Method == "auth" && probe.ID == "" {
			var n notification
			_ = json.Unmarshal(data, &n)
			var p struct {
				Status string `json:"status"`
				Message string `json:"message"`
				Data   struct {
					Username string `json:"username"`
					ConnID   string `json:"connId"`
				} `json:"data"`
			}
			_ = json.Unmarshal(n.Params, &p)
			if p.Status != "ok" {
				if p.Message == "" {
					p.Message = "authentication failed"
				}
				conn.Close()
				err := errors.New(p.Message)
				c.setState(false, false, err)
				return err
			}
			c.stateMu.Lock()
			c.connected = true
			c.authorized = true
			c.username = p.Data.Username
			c.connID = p.Data.ConnID
			c.lastErr = nil
			c.stateMu.Unlock()
			c.emitState()
			c.resubscribe()
			first = false
			continue
		}

		if first {
			// Anything before the auth reply means the server is not ours.
			conn.Close()
			return fmt.Errorf("unexpected message before authentication")
		}

		if probe.ID != "" {
			var resp response
			if json.Unmarshal(data, &resp) == nil {
				c.deliver(resp)
			}
			continue
		}
		if probe.Method != "" {
			c.dispatch(probe.Method, data)
		}
	}
}

func (c *Client) dispatch(method string, data []byte) {
	var n notification
	_ = json.Unmarshal(data, &n)
	params := n.Params
	if len(params) == 0 {
		params = json.RawMessage("null")
	}

	c.mu.Lock()
	hs := append([]func(json.RawMessage){}, c.handlers[method]...)
	c.mu.Unlock()

	for _, h := range hs {
		h(params)
	}
	if c.OnNotification != nil {
		c.OnNotification(method, params)
	}
}

func (c *Client) deliver(resp response) {
	c.mu.Lock()
	ch, ok := c.pending[resp.ID]
	if ok {
		delete(c.pending, resp.ID)
	}
	c.mu.Unlock()
	if !ok {
		return
	}
	ch <- resp
	close(ch)
}

func (c *Client) failPending(err error) {
	c.mu.Lock()
	pending := c.pending
	c.pending = map[string]chan response{}
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- response{Error: &Error{Code: -1, Message: err.Error()}}
		close(ch)
	}
}

// Call sends a request and waits for its result, decoding it into out when out
// is not nil.
func (c *Client) Call(method string, params any, out any) error {
	raw, err := c.CallRaw(method, params, 30*time.Second)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return nil
}

// CallRaw sends a request and returns the raw result.
func (c *Client) CallRaw(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	id := fmt.Sprintf("r%d", c.nextID.Add(1))
	ch := make(chan response, 1)

	c.mu.Lock()
	conn := c.conn
	if conn == nil {
		c.mu.Unlock()
		return nil, ErrNotConnected
	}
	c.pending[id] = ch
	c.mu.Unlock()

	msg := request{JSONRPC: "2.0", Method: method, Params: params, ID: id}
	if err := c.write(conn, msg); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-timer.C:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%s: timed out", method)
	case <-c.done:
		return nil, ErrNotConnected
	}
}

// Notify sends a notification (no reply).
func (c *Client) Notify(method string, params any) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	return c.write(conn, msg)
}

func (c *Client) write(conn *websocket.Conn, v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return conn.WriteJSON(v)
}

// Subscribe asks the server to push a data channel every interval (zero keeps
// the channel's own interval) and remembers it across reconnects.
func (c *Client) Subscribe(channel string, interval time.Duration) {
	ms := int(interval / time.Millisecond)
	c.subsMu.Lock()
	c.subs[channel] = ms
	c.subsMu.Unlock()
	params := map[string]any{"channel": channel}
	if ms > 0 {
		params["interval"] = ms
	}
	go func() { _ = c.Notify("sub.subscribe", params) }()
}

// Unsubscribe stops a channel.
func (c *Client) Unsubscribe(channel string) {
	c.subsMu.Lock()
	delete(c.subs, channel)
	c.subsMu.Unlock()
	go func() { _ = c.Notify("sub.unsubscribe", map[string]any{"channel": channel}) }()
}

func (c *Client) resubscribe() {
	c.subsMu.Lock()
	subs := make(map[string]int, len(c.subs))
	for k, v := range c.subs {
		subs[k] = v
	}
	c.subsMu.Unlock()
	for channel, ms := range subs {
		params := map[string]any{"channel": channel}
		if ms > 0 {
			params["interval"] = ms
		}
		_ = c.Notify("sub.subscribe", params)
	}
}

func (c *Client) setState(connected, authorized bool, err error) {
	c.stateMu.Lock()
	c.connected = connected
	c.authorized = authorized
	if err != nil {
		c.lastErr = err
	}
	c.stateMu.Unlock()
	c.emitState()
}

func (c *Client) emitState() {
	if c.OnState != nil {
		c.OnState(c.State())
	}
}
