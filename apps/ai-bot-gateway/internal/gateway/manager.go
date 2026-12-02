package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ai-bot-gateway/internal/webos"
	"github.com/gorilla/websocket"
)

// OutboundMedia describes an attachment produced by AI (`chat.media`) to send back to a platform.
type OutboundMedia struct {
	NodeID   string
	Path     string
	FileName string
	MimeType string
	Size     int64
	Caption  string
	Data     []byte
}

// InboundAttachment is an attachment uploaded from a platform user into WebOS storage.
type InboundAttachment struct {
	FileName string
	Data     []byte
}

// ChannelFieldSchema describes a UI configuration field for a platform channel.
type ChannelFieldSchema struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Type        string `json:"type"` // text | password | textarea
	Placeholder string `json:"placeholder,omitempty"`
}

// Channel is implemented by every messaging platform adapter (Telegram, Feishu, QQ, Weixin...).
type Channel interface {
	ID() string
	DisplayName() string
	Description() string
	Fields() []ChannelFieldSchema
	ClientContext() webos.ClientContext
	Start(ctx context.Context, cfg ChannelConfig, host *Manager) error
	SendText(ctx context.Context, routeKey string, text string) error
	SendMedia(ctx context.Context, routeKey string, media OutboundMedia) error
}

// StreamingChannel is optionally implemented by channels supporting live draft/edit streaming (e.g. Telegram).
type StreamingChannel interface {
	OnStreamDelta(ctx context.Context, routeKey, convID, delta, fullText string)
	OnStreamDone(ctx context.Context, routeKey, convID, fullText string)
	OnStreamError(ctx context.Context, routeKey, convID, errMsg string)
}

// StatusProvider is optionally implemented by channels exposing extra runtime state (e.g. Weixin QR code).
type StatusProvider interface {
	StatusExtra() map[string]interface{}
}

// ActionChannel is optionally implemented by channels supporting custom UI actions (e.g. start/refresh QR login).
type ActionChannel interface {
	HandleAction(ctx context.Context, action string, payload json.RawMessage) (interface{}, error)
}

// HostAware is optionally implemented by channels needing a manager reference before Start (e.g. HandleAction).
type HostAware interface {
	SetHost(host *Manager)
}

// ChannelLogLine records a single per-channel log entry.
type ChannelLogLine struct {
	Timestamp int64  `json:"timestamp"`
	Level     string `json:"level"` // info | warn | error
	Message   string `json:"message"`
}

// ChannelStatus is returned to the UI for each channel.
type ChannelStatus struct {
	ID          string                 `json:"id"`
	DisplayName string                 `json:"displayName"`
	Description string                 `json:"description"`
	Fields      []ChannelFieldSchema   `json:"fields"`
	Config      ChannelConfig          `json:"config"`
	State       string                 `json:"state"` // stopped | starting | running | reconnecting | error
	LastError   string                 `json:"lastError,omitempty"`
	StartedAt   int64                  `json:"startedAt,omitempty"`
	MessagesIn  int64                  `json:"messagesIn"`
	MessagesOut int64                  `json:"messagesOut"`
	Extra       map[string]interface{} `json:"extra,omitempty"`
}

type RouteTarget struct {
	ChannelID string
	RouteKey  string
}

type channelRuntime struct {
	mu          sync.Mutex
	channel     Channel
	state       string
	lastError   string
	startedAt   int64
	messagesIn  int64
	messagesOut int64
	cancel      context.CancelFunc
	done        chan struct{}
	logs        []ChannelLogLine
}

type convReplyState struct {
	ChannelID string
	RouteKey  string
	Buf       strings.Builder
}

// Manager supervises all platform channels independently and routes messages to/from WebOS.
type Manager struct {
	dataDir string
	client  *webos.Client

	cfgMu sync.RWMutex
	cfg   GatewayConfig

	chMu     sync.RWMutex
	channels map[string]*channelRuntime

	routeMu   sync.RWMutex
	routeConv map[string]string      // "channelID:routeKey" -> convID
	convRoute map[string]RouteTarget // convID -> RouteTarget

	replyMu sync.Mutex
	replies map[string]*convReplyState // convID -> active reply buffer

	kvMu sync.RWMutex
	kv   map[string]string

	parentCtx context.Context
}

// NewManager initializes the unified gateway manager.
func NewManager(dataDir string, client *webos.Client) *Manager {
	m := &Manager{
		dataDir:   dataDir,
		client:    client,
		cfg:       loadGatewayConfig(dataDir),
		channels:  make(map[string]*channelRuntime),
		routeConv: make(map[string]string),
		convRoute: make(map[string]RouteTarget),
		replies:   make(map[string]*convReplyState),
		kv:        make(map[string]string),
	}
	m.loadRoutes()
	m.loadKV()
	client.SetEventHandler(m.handleWebOSEvent)
	return m
}

// Register registers a platform channel adapter.
func (m *Manager) Register(ch Channel) {
	if ha, ok := ch.(HostAware); ok {
		ha.SetHost(m)
	}
	m.chMu.Lock()
	defer m.chMu.Unlock()
	m.channels[ch.ID()] = &channelRuntime{
		channel: ch,
		state:   "stopped",
	}
	m.cfgMu.Lock()
	if _, ok := m.cfg.Channels[ch.ID()]; !ok {
		m.cfg.Channels[ch.ID()] = ChannelConfig{
			ID:        ch.ID(),
			Enabled:   false,
			ProxyMode: ProxyModeDirect,
			Settings:  map[string]string{},
		}
	}
	m.cfgMu.Unlock()
}

// GetChannelConfig returns a snapshot of the saved configuration for a channel.
func (m *Manager) GetChannelConfig(id string) (ChannelConfig, bool) {
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	ch, ok := m.cfg.Channels[id]
	if !ok {
		return ChannelConfig{}, false
	}
	return cloneChannelConfig(ch), true
}

// StartAll launches all enabled channels under ctx.
func (m *Manager) StartAll(ctx context.Context) {
	m.parentCtx = ctx
	m.chMu.RLock()
	ids := make([]string, 0, len(m.channels))
	for id := range m.channels {
		ids = append(ids, id)
	}
	m.chMu.RUnlock()

	for _, id := range ids {
		m.cfgMu.RLock()
		enabled := m.cfg.Channels[id].Enabled
		m.cfgMu.RUnlock()
		if enabled {
			_ = m.StartChannel(id)
		}
	}
}

// StopAll stops all running channels cleanly.
func (m *Manager) StopAll() {
	m.chMu.RLock()
	ids := make([]string, 0, len(m.channels))
	for id := range m.channels {
		ids = append(ids, id)
	}
	m.chMu.RUnlock()

	for _, id := range ids {
		_ = m.StopChannel(id)
	}
}

// StartChannel starts a single channel in an isolated supervised goroutine.
func (m *Manager) StartChannel(id string) error {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", id)
	}

	m.cfgMu.RLock()
	cfg := cloneChannelConfig(m.cfg.Channels[id])
	m.cfgMu.RUnlock()

	rt.mu.Lock()
	if rt.cancel != nil {
		rt.mu.Unlock()
		return nil
	}
	baseCtx := m.parentCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	chCtx, cancel := context.WithCancel(baseCtx)
	done := make(chan struct{})
	rt.cancel = cancel
	rt.done = done
	rt.state = "starting"
	rt.lastError = ""
	rt.startedAt = time.Now().UnixMilli()
	rt.mu.Unlock()

	// Register client context in WebOS
	cc := rt.channel.ClientContext()
	if cc.ID == "" {
		cc.ID = "bot-" + id
	}
	_ = m.client.RegisterClientContext(chCtx, cc)

	m.LogChannel(id, "info", "网络模式: "+ProxyDescription(cfg))
	go m.runChannelSupervised(chCtx, rt, cfg, done)
	return nil
}

func (m *Manager) runChannelSupervised(ctx context.Context, rt *channelRuntime, cfg ChannelConfig, done chan struct{}) {
	defer close(done)
	id := rt.channel.ID()
	backoff := 3 * time.Second

	for {
		if ctx.Err() != nil {
			break
		}

		var runErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					runErr = fmt.Errorf("panic recovered: %v", r)
				}
			}()
			runErr = rt.channel.Start(ctx, cfg, m)
		}()

		if ctx.Err() != nil {
			break
		}

		rt.mu.Lock()
		if runErr != nil {
			rt.lastError = runErr.Error()
			rt.state = "reconnecting"
		} else {
			rt.state = "reconnecting"
		}
		rt.mu.Unlock()

		if runErr != nil {
			m.LogChannel(id, "error", fmt.Sprintf("通道异常退出，%s 后自动重连: %v", backoff, runErr))
		} else {
			m.LogChannel(id, "warn", fmt.Sprintf("通道退出，%s 后自动重连", backoff))
		}

		select {
		case <-ctx.Done():
			break
		case <-time.After(backoff):
		}
		if ctx.Err() != nil {
			break
		}
		// Reload latest config before retrying
		m.cfgMu.RLock()
		cfg = cloneChannelConfig(m.cfg.Channels[id])
		m.cfgMu.RUnlock()

		if backoff < 15*time.Second {
			backoff *= 2
			if backoff > 15*time.Second {
				backoff = 15 * time.Second
			}
		}
	}

	rt.mu.Lock()
	rt.state = "stopped"
	rt.cancel = nil
	rt.done = nil
	rt.mu.Unlock()
}

// StopChannel stops only the named channel without affecting any other channels.
func (m *Manager) StopChannel(id string) error {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", id)
	}

	rt.mu.Lock()
	cancel := rt.cancel
	done := rt.done
	rt.mu.Unlock()

	if cancel != nil {
		cancel()
		if done != nil {
			select {
			case <-done:
			case <-time.After(4 * time.Second):
			}
		}
	}

	cc := rt.channel.ClientContext()
	if cc.ID != "" {
		uCtx, uCancel := context.WithTimeout(context.Background(), 2*time.Second)
		m.client.UnregisterClientContext(uCtx, cc.ID)
		uCancel()
	}

	rt.mu.Lock()
	rt.state = "stopped"
	rt.cancel = nil
	rt.done = nil
	rt.mu.Unlock()
	m.LogChannel(id, "info", "通道已停止")
	return nil
}

// RestartChannel restarts only the named channel.
func (m *Manager) RestartChannel(id string) error {
	if err := m.StopChannel(id); err != nil {
		return err
	}
	return m.StartChannel(id)
}

// SetChannelState updates a channel's runtime state & error (called by channel adapters).
func (m *Manager) SetChannelState(id, state, lastErr string) {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return
	}
	rt.mu.Lock()
	rt.state = state
	rt.lastError = lastErr
	rt.mu.Unlock()
}

// UpdateChannelConfig persists new config and applies start/stop/restart if enabled state changed or running.
func (m *Manager) UpdateChannelConfig(id string, next ChannelConfig) error {
	m.chMu.RLock()
	_, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", id)
	}

	next.ID = id
	if next.Settings == nil {
		next.Settings = map[string]string{}
	}
	if err := NormalizeAndValidateProxy(&next); err != nil {
		return err
	}

	m.cfgMu.Lock()
	m.cfg.Channels[id] = cloneChannelConfig(next)
	err := saveGatewayConfig(m.dataDir, m.cfg)
	m.cfgMu.Unlock()
	if err != nil {
		return err
	}

	if next.Enabled {
		return m.RestartChannel(id)
	}
	return m.StopChannel(id)
}

// UpdateChannelSettings updates specific keys inside a channel's settings (e.g., saving Weixin QR token).
func (m *Manager) UpdateChannelSettings(id string, updates map[string]string, enable *bool) error {
	m.cfgMu.Lock()
	ch, ok := m.cfg.Channels[id]
	if !ok {
		m.cfgMu.Unlock()
		return fmt.Errorf("unknown channel: %s", id)
	}
	ch = cloneChannelConfig(ch)
	if ch.Settings == nil {
		ch.Settings = make(map[string]string)
	}
	for k, v := range updates {
		ch.Settings[k] = v
	}
	if enable != nil {
		ch.Enabled = *enable
	}
	m.cfg.Channels[id] = ch
	err := saveGatewayConfig(m.dataDir, m.cfg)
	m.cfgMu.Unlock()
	return err
}

// StatusList returns sorted status snapshots for all registered channels.
func (m *Manager) StatusList() []ChannelStatus {
	m.chMu.RLock()
	rts := make([]*channelRuntime, 0, len(m.channels))
	for _, rt := range m.channels {
		rts = append(rts, rt)
	}
	m.chMu.RUnlock()

	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()

	out := make([]ChannelStatus, 0, len(rts))
	for _, rt := range rts {
		id := rt.channel.ID()
		rt.mu.Lock()
		st := ChannelStatus{
			ID:          id,
			DisplayName: rt.channel.DisplayName(),
			Description: rt.channel.Description(),
			Fields:      rt.channel.Fields(),
			Config:      cloneChannelConfig(m.cfg.Channels[id]),
			State:       rt.state,
			LastError:   rt.lastError,
			StartedAt:   rt.startedAt,
			MessagesIn:  rt.messagesIn,
			MessagesOut: rt.messagesOut,
		}
		rt.mu.Unlock()
		if sp, ok := rt.channel.(StatusProvider); ok {
			st.Extra = sp.StatusExtra()
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}

// GetChannelLogs returns recent log lines for a channel.
func (m *Manager) GetChannelLogs(id string) []ChannelLogLine {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return []ChannelLogLine{}
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]ChannelLogLine(nil), rt.logs...)
}

// ClearChannelLogs clears logs for a channel.
func (m *Manager) ClearChannelLogs(id string) {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return
	}
	rt.mu.Lock()
	rt.logs = nil
	rt.mu.Unlock()
}

// LogChannel records a log line for a channel.
func (m *Manager) LogChannel(id, level, msg string) {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return
	}
	entry := ChannelLogLine{
		Timestamp: time.Now().UnixMilli(),
		Level:     level,
		Message:   msg,
	}
	rt.mu.Lock()
	rt.logs = append(rt.logs, entry)
	if len(rt.logs) > 200 {
		rt.logs = append([]ChannelLogLine(nil), rt.logs[len(rt.logs)-200:]...)
	}
	rt.mu.Unlock()
}

// HandleChannelAction invokes a channel's custom UI action.
func (m *Manager) HandleChannelAction(ctx context.Context, id, action string, payload json.RawMessage) (interface{}, error) {
	m.chMu.RLock()
	rt, ok := m.channels[id]
	m.chMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown channel: %s", id)
	}
	ac, ok := rt.channel.(ActionChannel)
	if !ok {
		return nil, fmt.Errorf("channel %s does not support actions", id)
	}
	return ac.HandleAction(ctx, action, payload)
}

// HTTPClientForChannel builds an HTTP client obeying the channel's isolated proxy configuration.
// In direct mode (the default), Proxy is explicitly nil so system HTTP_PROXY/HTTPS_PROXY env vars never leak.
func (m *Manager) HTTPClientForChannel(cfg ChannelConfig, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	var tr *http.Transport
	if def, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = def.Clone()
	} else {
		tr = &http.Transport{}
	}

	mode, u, err := ResolveChannelProxy(cfg)
	switch {
	case err == nil && mode == ProxyModeCustom && u != nil:
		tr.Proxy = http.ProxyURL(u)
	case mode == ProxyModeSystem:
		tr.Proxy = http.ProxyFromEnvironment
	default:
		tr.Proxy = nil
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

// WebSocketDialerForChannel builds a WebSocket dialer obeying the channel's isolated proxy configuration.
func (m *Manager) WebSocketDialerForChannel(cfg ChannelConfig, handshakeTimeout time.Duration) *websocket.Dialer {
	if handshakeTimeout <= 0 {
		handshakeTimeout = 15 * time.Second
	}
	dialer := &websocket.Dialer{
		HandshakeTimeout: handshakeTimeout,
	}
	mode, u, err := ResolveChannelProxy(cfg)
	switch {
	case err == nil && mode == ProxyModeCustom && u != nil:
		dialer.Proxy = http.ProxyURL(u)
	case mode == ProxyModeSystem:
		dialer.Proxy = http.ProxyFromEnvironment
	default:
		dialer.Proxy = nil
	}
	return dialer
}

// HTTPClientForProxy returns an HTTP client configured with an optional explicit proxy URL (direct when empty).
func (m *Manager) HTTPClientForProxy(proxyURL string, timeout time.Duration) *http.Client {
	cfg := ChannelConfig{Proxy: proxyURL}
	if strings.TrimSpace(proxyURL) != "" {
		cfg.ProxyMode = ProxyModeCustom
	} else {
		cfg.ProxyMode = ProxyModeDirect
	}
	return m.HTTPClientForChannel(cfg, timeout)
}

// AuthorizeOrCheck enforces channel whitelist; auto-authorizes first user when whitelist is empty.
// Returns (allowed, newlyAuthorized).
func (m *Manager) AuthorizeOrCheck(channelID, senderID string) (bool, bool) {
	senderID = strings.TrimSpace(senderID)
	if senderID == "" {
		return false, false
	}

	m.cfgMu.Lock()
	defer m.cfgMu.Unlock()

	ch := m.cfg.Channels[channelID]
	if len(ch.AllowedIDs) == 0 {
		ch.AllowedIDs = []string{senderID}
		m.cfg.Channels[channelID] = ch
		_ = saveGatewayConfig(m.dataDir, m.cfg)
		return true, true
	}
	for _, allowed := range ch.AllowedIDs {
		if strings.TrimSpace(allowed) == senderID {
			return true, false
		}
	}
	return false, false
}

// SubmitMessage routes an incoming platform message (plus optional attachments) to WebOS AI.
func (m *Manager) SubmitMessage(ctx context.Context, channelID, routeKey, text string, attachments []InboundAttachment) error {
	m.chMu.RLock()
	rt, ok := m.channels[channelID]
	m.chMu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	var parts []string
	if strings.TrimSpace(text) != "" {
		parts = append(parts, strings.TrimSpace(text))
	}
	for _, att := range attachments {
		if len(att.Data) == 0 {
			continue
		}
		remoteDir := fmt.Sprintf("~/webos-uploads/%s", channelID)
		savedPath, err := m.client.UploadFile(ctx, "local_1", remoteDir, att.FileName, att.Data)
		if err != nil {
			m.LogChannel(channelID, "error", fmt.Sprintf("上传附件 %s 失败: %v", att.FileName, err))
			continue
		}
		parts = append(parts, fmt.Sprintf("[文件: local_1:%s]", savedPath))
	}

	content := strings.Join(parts, "\n")
	if strings.TrimSpace(content) == "" {
		return nil
	}

	rt.mu.Lock()
	rt.messagesIn++
	rt.mu.Unlock()

	convID := m.getConversationID(channelID, routeKey)
	cc := rt.channel.ClientContext()
	res, err := m.client.ChatSend(ctx, convID, content, cc.ID)
	if err != nil {
		return err
	}
	if !res.Accepted {
		reason := res.Reason
		if reason == "" {
			reason = "AI 请求未接受"
		}
		return fmt.Errorf("%s", reason)
	}
	if res.ConversationID != "" {
		m.bindConversation(channelID, routeKey, res.ConversationID)
	}
	return nil
}

func (m *Manager) handleWebOSEvent(method string, params json.RawMessage) {
	switch method {
	case "chat.delta":
		var d struct {
			ConversationID string `json:"conversationId"`
			Content        string `json:"content"`
		}
		if json.Unmarshal(params, &d) != nil || d.ConversationID == "" {
			return
		}
		target, ok := m.lookupRoute(d.ConversationID)
		if !ok {
			return
		}
		m.replyMu.Lock()
		rs, exists := m.replies[d.ConversationID]
		if !exists {
			rs = &convReplyState{ChannelID: target.ChannelID, RouteKey: target.RouteKey}
			m.replies[d.ConversationID] = rs
		}
		rs.Buf.WriteString(d.Content)
		fullText := rs.Buf.String()
		m.replyMu.Unlock()

		if ch := m.getChannel(target.ChannelID); ch != nil {
			if sc, ok := ch.(StreamingChannel); ok {
				sc.OnStreamDelta(context.Background(), target.RouteKey, d.ConversationID, d.Content, fullText)
			}
		}

	case "chat.done":
		var d struct {
			ConversationID string `json:"conversationId"`
			FullText       string `json:"fullText"`
		}
		if json.Unmarshal(params, &d) != nil || d.ConversationID == "" {
			return
		}
		target, ok := m.lookupRoute(d.ConversationID)
		if !ok {
			return
		}
		m.replyMu.Lock()
		rs := m.replies[d.ConversationID]
		delete(m.replies, d.ConversationID)
		m.replyMu.Unlock()

		text := strings.TrimSpace(d.FullText)
		if text == "" && rs != nil {
			text = strings.TrimSpace(rs.Buf.String())
		}
		if text == "" {
			return
		}
		m.deliverText(target.ChannelID, target.RouteKey, d.ConversationID, text, true)

	case "chat.error":
		var d struct {
			ConversationID string `json:"conversationId"`
			Message        string `json:"message"`
			Error          string `json:"error"`
		}
		if json.Unmarshal(params, &d) != nil || d.ConversationID == "" {
			return
		}
		errMsg := d.Message
		if errMsg == "" {
			errMsg = d.Error
		}
		target, ok := m.lookupRoute(d.ConversationID)
		if !ok {
			return
		}
		m.replyMu.Lock()
		delete(m.replies, d.ConversationID)
		m.replyMu.Unlock()

		if strings.Contains(errMsg, "对话不存在") {
			m.clearConversation(target.ChannelID, target.RouteKey)
		}
		if ch := m.getChannel(target.ChannelID); ch != nil {
			if sc, ok := ch.(StreamingChannel); ok {
				sc.OnStreamError(context.Background(), target.RouteKey, d.ConversationID, errMsg)
				return
			}
		}
		if errMsg != "" {
			m.deliverText(target.ChannelID, target.RouteKey, d.ConversationID, "AI 错误: "+errMsg, false)
		}

	case "chat.command_result":
		var d struct {
			ConversationID       string `json:"conversationId"`
			Command              string `json:"command"`
			Text                 string `json:"text"`
			IsError              bool   `json:"isError"`
			ClearHistory         bool   `json:"clearHistory"`
			TargetConversationID string `json:"targetConversationId"`
		}
		if json.Unmarshal(params, &d) != nil {
			return
		}
		target, ok := m.lookupRoute(d.ConversationID)
		if !ok {
			return
		}
		if d.ClearHistory {
			m.clearConversation(target.ChannelID, target.RouteKey)
		}
		if strings.TrimSpace(d.TargetConversationID) != "" {
			m.bindConversation(target.ChannelID, target.RouteKey, d.TargetConversationID)
		}
		if strings.TrimSpace(d.Text) != "" {
			m.deliverText(target.ChannelID, target.RouteKey, d.ConversationID, d.Text, false)
		}

	case "chat.media":
		var d struct {
			ConversationID string `json:"conversationId"`
			Attachment     struct {
				NodeID   string `json:"nodeId"`
				Path     string `json:"path"`
				FileName string `json:"fileName"`
				MimeType string `json:"mimeType"`
				Size     int64  `json:"size"`
				Caption  string `json:"caption"`
			} `json:"attachment"`
		}
		if json.Unmarshal(params, &d) != nil || d.ConversationID == "" {
			return
		}
		target, ok := m.lookupRoute(d.ConversationID)
		if !ok {
			return
		}
		go m.deliverMedia(target.ChannelID, target.RouteKey, OutboundMedia{
			NodeID:   d.Attachment.NodeID,
			Path:     d.Attachment.Path,
			FileName: d.Attachment.FileName,
			MimeType: d.Attachment.MimeType,
			Size:     d.Attachment.Size,
			Caption:  d.Attachment.Caption,
		})
	}
}

func (m *Manager) deliverText(channelID, routeKey, convID, text string, fromStream bool) {
	ch := m.getChannel(channelID)
	if ch == nil {
		return
	}
	if fromStream {
		if sc, ok := ch.(StreamingChannel); ok {
			sc.OnStreamDone(context.Background(), routeKey, convID, text)
			m.incOut(channelID)
			return
		}
	}
	if err := ch.SendText(context.Background(), routeKey, text); err != nil {
		m.LogChannel(channelID, "error", fmt.Sprintf("发送回复失败 (%s): %v", routeKey, err))
		return
	}
	m.incOut(channelID)
}

func (m *Manager) deliverMedia(channelID, routeKey string, media OutboundMedia) {
	ch := m.getChannel(channelID)
	if ch == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	data, err := m.client.DownloadFile(ctx, media.NodeID, media.Path)
	if err != nil {
		m.LogChannel(channelID, "error", fmt.Sprintf("读取媒体文件失败 (%s): %v", media.Path, err))
		_ = ch.SendText(ctx, routeKey, fmt.Sprintf("📎 %s (发送失败: %v)", media.FileName, err))
		return
	}
	media.Data = data
	if media.FileName == "" {
		media.FileName = filepath.Base(media.Path)
	}
	if err := ch.SendMedia(ctx, routeKey, media); err != nil {
		m.LogChannel(channelID, "error", fmt.Sprintf("发送媒体失败 (%s): %v", media.FileName, err))
		_ = ch.SendText(ctx, routeKey, fmt.Sprintf("📎 %s (发送失败: %v)", media.FileName, err))
		return
	}
	m.incOut(channelID)
}

func (m *Manager) incOut(channelID string) {
	m.chMu.RLock()
	rt := m.channels[channelID]
	m.chMu.RUnlock()
	if rt != nil {
		rt.mu.Lock()
		rt.messagesOut++
		rt.mu.Unlock()
	}
}

func (m *Manager) getChannel(id string) Channel {
	m.chMu.RLock()
	rt := m.channels[id]
	m.chMu.RUnlock()
	if rt == nil {
		return nil
	}
	return rt.channel
}

func routeKeyCompound(channelID, routeKey string) string {
	return channelID + ":" + strings.TrimSpace(routeKey)
}

func (m *Manager) getConversationID(channelID, routeKey string) string {
	key := routeKeyCompound(channelID, routeKey)
	m.routeMu.RLock()
	defer m.routeMu.RUnlock()
	return m.routeConv[key]
}

func (m *Manager) bindConversation(channelID, routeKey, convID string) {
	if convID == "" || convID == "scheduled_ai" {
		return
	}
	key := routeKeyCompound(channelID, routeKey)
	m.routeMu.Lock()
	if prev := m.routeConv[key]; prev != "" && prev != convID {
		delete(m.convRoute, prev)
	}
	m.routeConv[key] = convID
	m.convRoute[convID] = RouteTarget{ChannelID: channelID, RouteKey: routeKey}
	m.saveRoutesLocked()
	m.routeMu.Unlock()
}

func (m *Manager) clearConversation(channelID, routeKey string) {
	key := routeKeyCompound(channelID, routeKey)
	m.routeMu.Lock()
	if prev := m.routeConv[key]; prev != "" {
		delete(m.convRoute, prev)
	}
	delete(m.routeConv, key)
	m.saveRoutesLocked()
	m.routeMu.Unlock()
}

func (m *Manager) lookupRoute(convID string) (RouteTarget, bool) {
	m.routeMu.RLock()
	defer m.routeMu.RUnlock()
	t, ok := m.convRoute[convID]
	return t, ok
}

func (m *Manager) loadRoutes() {
	path := filepath.Join(m.dataDir, "routes.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var saved map[string]string
	if json.Unmarshal(raw, &saved) != nil {
		return
	}
	m.routeMu.Lock()
	for k, convID := range saved {
		parts := strings.SplitN(k, ":", 2)
		if len(parts) == 2 && convID != "" {
			m.routeConv[k] = convID
			m.convRoute[convID] = RouteTarget{ChannelID: parts[0], RouteKey: parts[1]}
		}
	}
	m.routeMu.Unlock()
}

func (m *Manager) saveRoutesLocked() {
	_ = os.MkdirAll(m.dataDir, 0755)
	path := filepath.Join(m.dataDir, "routes.json")
	raw, _ := json.MarshalIndent(m.routeConv, "", "  ")
	_ = os.WriteFile(path, raw, 0600)
}

// GetKV / SetKV provide simple persistent key-value storage for channel cursors/tokens (e.g. Weixin sync_buf, context_token).
func (m *Manager) GetKV(key string) string {
	m.kvMu.RLock()
	defer m.kvMu.RUnlock()
	return m.kv[key]
}

func (m *Manager) SetKV(key, val string) {
	m.kvMu.Lock()
	if val == "" {
		delete(m.kv, key)
	} else {
		m.kv[key] = val
	}
	raw, _ := json.MarshalIndent(m.kv, "", "  ")
	m.kvMu.Unlock()
	_ = os.MkdirAll(m.dataDir, 0755)
	_ = os.WriteFile(filepath.Join(m.dataDir, "kv.json"), raw, 0600)
}

func (m *Manager) loadKV() {
	raw, err := os.ReadFile(filepath.Join(m.dataDir, "kv.json"))
	if err != nil {
		return
	}
	var loaded map[string]string
	if json.Unmarshal(raw, &loaded) == nil && loaded != nil {
		m.kv = loaded
	}
}

func cloneChannelConfig(c ChannelConfig) ChannelConfig {
	cp := ChannelConfig{
		ID:        c.ID,
		Enabled:   c.Enabled,
		ProxyMode: c.ProxyMode,
		Proxy:     c.Proxy,
	}
	if len(c.AllowedIDs) > 0 {
		cp.AllowedIDs = append([]string(nil), c.AllowedIDs...)
	}
	cp.Settings = make(map[string]string, len(c.Settings))
	for k, v := range c.Settings {
		cp.Settings[k] = v
	}
	return cp
}
