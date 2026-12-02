package webos

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// ClientContext matches WebOS ai.ClientContext registration payload.
type ClientContext struct {
	ID           string            `json:"id"`
	Platform     string            `json:"platform"`
	DisplayName  string            `json:"displayName"`
	Capabilities []string          `json:"capabilities,omitempty"`
	Constraints  []string          `json:"constraints,omitempty"`
	SystemHint   string            `json:"systemHint,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// EnqueueResult matches WebOS chat.send response.
type EnqueueResult struct {
	Accepted       bool   `json:"accepted"`
	Reason         string `json:"reason,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	QueueLength    int    `json:"queueLength,omitempty"`
}

// Client maintains an auto-reconnecting JSON-RPC 2.0 WebSocket + HTTP connection to WebOS.
type Client struct {
	baseURL  string
	wsURL    string
	apiToken string

	httpClient *http.Client
	reqSeq     atomic.Uint64

	connMu   sync.RWMutex
	conn     *websocket.Conn
	writeMu  sync.Mutex
	connID   string
	authed   bool
	lastErr  string

	pendMu  sync.Mutex
	pending map[string]chan rpcResult

	ctxMu    sync.RWMutex
	contexts map[string]ClientContext

	eventMu      sync.RWMutex
	eventHandler func(method string, params json.RawMessage)
}

type rpcResult struct {
	Result json.RawMessage
	Err    error
}

// NewClient creates a WebOS client using baseURL, wsURL, and apiToken.
func NewClient(baseURL, wsURL, apiToken string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	wsURL = strings.TrimSpace(wsURL)
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8080"
	}
	if wsURL == "" {
		wsURL = strings.Replace(baseURL, "http://", "ws://", 1)
		wsURL = strings.Replace(wsURL, "https://", "wss://", 1) + "/api/ws"
	}
	return &Client{
		baseURL:    baseURL,
		wsURL:      wsURL,
		apiToken:   strings.TrimSpace(apiToken),
		httpClient: &http.Client{Timeout: 60 * time.Second},
		pending:    make(map[string]chan rpcResult),
		contexts:   make(map[string]ClientContext),
	}
}

// SetEventHandler sets the callback invoked for unsolicited server notifications.
func (c *Client) SetEventHandler(fn func(method string, params json.RawMessage)) {
	c.eventMu.Lock()
	c.eventHandler = fn
	c.eventMu.Unlock()
}

// IsConnected returns whether the WebSocket session is authenticated and ready.
func (c *Client) IsConnected() bool {
	c.connMu.RLock()
	defer c.connMu.RUnlock()
	return c.authed && c.conn != nil
}

// LastError returns the most recent connection error, if any.
func (c *Client) LastError() string {
	c.connMu.RLock()
	defer c.connMu.RUnlock()
	return c.lastErr
}

// Run maintains the WebSocket connection until ctx is cancelled.
func (c *Client) Run(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.setDisconnected(err.Error())
			log.Printf("[WebOS-WS] disconnected: %v (reconnecting in %s)", err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (c *Client) setDisconnected(errMsg string) {
	c.connMu.Lock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	c.authed = false
	c.connID = ""
	if errMsg != "" {
		c.lastErr = errMsg
	}
	c.connMu.Unlock()

	c.pendMu.Lock()
	for id, ch := range c.pending {
		ch <- rpcResult{Err: fmt.Errorf("connection closed")}
		delete(c.pending, id)
	}
	c.pendMu.Unlock()
}

func (c *Client) connectAndServe(ctx context.Context) error {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, c.wsURL, nil)
	if err != nil {
		return err
	}

	// Send first-message auth
	authMsg := map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  "auth",
		"params":  map[string]string{"token": c.apiToken},
	}
	if err := conn.WriteJSON(authMsg); err != nil {
		_ = conn.Close()
		return fmt.Errorf("send auth: %w", err)
	}

	var authResp struct {
		Method string `json:"method"`
		Params struct {
			Status  string `json:"status"`
			Message string `json:"message"`
			Data    struct {
				ConnID string `json:"connId"`
			} `json:"data"`
		} `json:"params"`
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := conn.ReadJSON(&authResp); err != nil {
		_ = conn.Close()
		return fmt.Errorf("read auth response: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if authResp.Params.Status != "ok" {
		_ = conn.Close()
		return fmt.Errorf("auth failed: %s", authResp.Params.Message)
	}

	c.connMu.Lock()
	c.conn = conn
	c.connID = authResp.Params.Data.ConnID
	c.authed = true
	c.lastErr = ""
	c.connMu.Unlock()

	log.Printf("[WebOS-WS] connected & authenticated (connId=%s)", authResp.Params.Data.ConnID)

	// Re-register any active client contexts on reconnect.
	go func() {
		c.ctxMu.RLock()
		ctxs := make([]ClientContext, 0, len(c.contexts))
		for _, cc := range c.contexts {
			ctxs = append(ctxs, cc)
		}
		c.ctxMu.RUnlock()
		for _, cc := range ctxs {
			rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_, _ = c.Request(rCtx, "client_context.register", cc)
			cancel()
		}
	}()

	// Heartbeat loop
	pingStop := make(chan struct{})
	defer close(pingStop)
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-pingStop:
				return
			case <-ticker.C:
				pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				_, err := c.Request(pCtx, "ping", map[string]interface{}{})
				cancel()
				if err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	// Close connection if parent ctx is cancelled
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-pingStop:
		}
	}()

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			c.setDisconnected(err.Error())
			return err
		}
		c.handleIncoming(raw)
	}
}

func (c *Client) handleIncoming(raw []byte) {
	var msg struct {
		ID     interface{}     `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return
	}

	if msg.ID != nil {
		idStr := fmt.Sprintf("%v", msg.ID)
		c.pendMu.Lock()
		ch, ok := c.pending[idStr]
		if ok {
			delete(c.pending, idStr)
		}
		c.pendMu.Unlock()
		if ok {
			if msg.Error != nil {
				ch <- rpcResult{Err: fmt.Errorf("%s", msg.Error.Message)}
			} else {
				ch <- rpcResult{Result: msg.Result}
			}
		}
		return
	}

	if msg.Method != "" {
		c.eventMu.RLock()
		fn := c.eventHandler
		c.eventMu.RUnlock()
		if fn != nil {
			fn(msg.Method, msg.Params)
		}
	}
}

// Request sends a JSON-RPC 2.0 request over WebSocket and waits for its response.
func (c *Client) Request(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	c.connMu.RLock()
	conn := c.conn
	authed := c.authed
	c.connMu.RUnlock()
	if conn == nil || !authed {
		return nil, fmt.Errorf("webos websocket not connected")
	}

	id := fmt.Sprintf("gw_%d", c.reqSeq.Add(1))
	ch := make(chan rpcResult, 1)

	c.pendMu.Lock()
	c.pending[id] = ch
	c.pendMu.Unlock()

	req := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}

	c.writeMu.Lock()
	err := conn.WriteJSON(req)
	c.writeMu.Unlock()
	if err != nil {
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return nil, err
	}

	select {
	case res := <-ch:
		return res.Result, res.Err
	case <-ctx.Done():
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return nil, ctx.Err()
	}
}

// RegisterClientContext registers a channel identity and caches it for automatic re-registration.
func (c *Client) RegisterClientContext(ctx context.Context, cc ClientContext) error {
	c.ctxMu.Lock()
	c.contexts[cc.ID] = cc
	c.ctxMu.Unlock()

	if !c.IsConnected() {
		return nil
	}
	_, err := c.Request(ctx, "client_context.register", cc)
	return err
}

// UnregisterClientContext removes a channel identity.
func (c *Client) UnregisterClientContext(ctx context.Context, id string) {
	c.ctxMu.Lock()
	delete(c.contexts, id)
	c.ctxMu.Unlock()

	if c.IsConnected() {
		_, _ = c.Request(ctx, "client_context.unregister", map[string]string{"id": id})
	}
}

// ChatSend sends a message or slash command to WebOS AI.
func (c *Client) ChatSend(ctx context.Context, conversationID, messageContent, clientID string) (EnqueueResult, error) {
	raw, err := c.Request(ctx, "chat.send", map[string]interface{}{
		"conversationId": conversationID,
		"messageContent": messageContent,
		"clientId":       clientID,
	})
	if err != nil {
		return EnqueueResult{}, err
	}
	var res EnqueueResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return EnqueueResult{}, err
	}
	return res, nil
}

// UploadFile uploads a binary payload to WebOS storage via HTTP API and returns its normalized path.
func (c *Client) UploadFile(ctx context.Context, nodeID, remoteDir, filename string, data []byte) (string, error) {
	if nodeID == "" {
		nodeID = "local_1"
	}
	if remoteDir == "" {
		remoteDir = "~/webos-uploads"
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("path", remoteDir)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("%s/api/fs/%s/upload", c.baseURL, url.PathEscape(nodeID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if c.apiToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("upload failed (%d): %s", resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		Data struct {
			Path string `json:"path"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err == nil && parsed.Data.Path != "" {
		return parsed.Data.Path, nil
	}
	return strings.TrimRight(remoteDir, "/") + "/" + filename, nil
}

// DownloadFile downloads a file from WebOS storage via HTTP API using API token auth.
func (c *Client) DownloadFile(ctx context.Context, nodeID, filePath string) ([]byte, error) {
	if nodeID == "" {
		nodeID = "local_1"
	}
	endpoint := fmt.Sprintf("%s/api/fs/%s/download?path=%s",
		c.baseURL,
		url.PathEscape(nodeID),
		url.QueryEscape(filePath),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.apiToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("download failed (%d): %s", resp.StatusCode, string(msg))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 50<<20))
}
