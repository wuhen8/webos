package qq

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ai-bot-gateway/internal/gateway"
	"ai-bot-gateway/internal/webos"

	"github.com/gorilla/websocket"
)

const (
	qqAPIBase  = "https://api.sgroup.qq.com"
	qqTokenAPI = "https://bots.qq.com/app/getAppAccessToken"
)

// Channel implements the QQ Bot adapter using native Go WebSocket gateway + OpenAPI.
type Channel struct {
	mu          sync.RWMutex
	host        *gateway.Manager
	appID       string
	appSecret   string
	httpClient  *http.Client
	accessToken string
	tokenExpire int64

	wsWrite sync.Mutex
	msgSeq  atomic.Uint64
	lastSeq atomic.Int64
}

func New() *Channel {
	return &Channel{}
}

func (c *Channel) ID() string          { return "qq" }
func (c *Channel) DisplayName() string { return "QQ Bot" }
func (c *Channel) Description() string {
	return "接入 QQ 官方机器人开放平台（私聊 / 群聊 @ / 频道），支持 Markdown 与图片/文件收发"
}

func (c *Channel) Fields() []gateway.ChannelFieldSchema {
	return []gateway.ChannelFieldSchema{
		{Key: "app_id", Label: "App ID", Type: "text", Placeholder: "QQ Bot App ID"},
		{Key: "app_secret", Label: "Client Secret", Type: "password", Placeholder: "QQ Bot Client Secret"},
	}
}

func (c *Channel) ClientContext() webos.ClientContext {
	return webos.ClientContext{
		ID:           "bot-qq",
		Platform:     "qq",
		DisplayName:  "QQ Bot",
		Capabilities: []string{"markdown_basic", "code_blocks", "bold", "italic", "links"},
		Constraints:  []string{"no_latex", "no_html"},
		SystemHint:   "当前用户通过 QQ 客户端与你对话。请使用简洁的 Markdown 格式，避免复杂表格、LaTeX 公式与原生 HTML。",
	}
}

func (c *Channel) Start(ctx context.Context, cfg gateway.ChannelConfig, host *gateway.Manager) error {
	appID := strings.TrimSpace(cfg.Settings["app_id"])
	appSecret := strings.TrimSpace(cfg.Settings["app_secret"])
	if appID == "" || appSecret == "" {
		host.SetChannelState(c.ID(), "error", "未配置 app_id 或 app_secret")
		return fmt.Errorf("未配置 app_id 或 app_secret")
	}

	client := host.HTTPClientForChannel(cfg, 30*time.Second)

	c.mu.Lock()
	c.host = host
	c.appID = appID
	c.appSecret = appSecret
	c.httpClient = client
	c.accessToken = ""
	c.tokenExpire = 0
	c.mu.Unlock()

	tok, err := c.ensureToken(ctx, true)
	if err != nil {
		host.SetChannelState(c.ID(), "error", err.Error())
		return err
	}

	gwURL, err := c.fetchGateway(ctx, tok)
	if err != nil {
		host.SetChannelState(c.ID(), "error", err.Error())
		return err
	}

	dialer := host.WebSocketDialerForChannel(cfg, 15*time.Second)
	headers := http.Header{"Authorization": []string{"QQBot " + tok}}
	conn, _, err := dialer.DialContext(ctx, gwURL, headers)
	if err != nil {
		host.SetChannelState(c.ID(), "error", err.Error())
		return fmt.Errorf("qq ws dial: %w", err)
	}
	defer conn.Close()

	stopCh := make(chan struct{})
	defer close(stopCh)

	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stopCh:
		}
	}()

	// Token refresh watcher: exit cleanly when token is near expiry so supervisor reconnects cleanly.
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
				c.mu.RLock()
				exp := c.tokenExpire
				c.mu.RUnlock()
				if exp > 0 && time.Now().Unix() >= exp-120 {
					host.LogChannel(c.ID(), "info", "QQ AccessToken 即将过期，主动刷新重连")
					_ = conn.Close()
					return
				}
			}
		}
	}()

	var hbCancel context.CancelFunc
	defer func() {
		if hbCancel != nil {
			hbCancel()
		}
	}()

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var msg struct {
			Op   int             `json:"op"`
			Type string          `json:"t"`
			D    json.RawMessage `json:"d"`
			S    int64           `json:"s"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if msg.S > 0 {
			c.lastSeq.Store(msg.S)
		}

		switch msg.Op {
		case 10: // Hello
			var hello struct {
				HeartbeatInterval int `json:"heartbeat_interval"`
			}
			_ = json.Unmarshal(msg.D, &hello)
			if hello.HeartbeatInterval <= 0 {
				hello.HeartbeatInterval = 30000
			}
			if hbCancel != nil {
				hbCancel()
			}
			var hbCtx context.Context
			hbCtx, hbCancel = context.WithCancel(ctx)
			go c.heartbeatLoop(hbCtx, conn, time.Duration(hello.HeartbeatInterval)*time.Millisecond)

			if err := c.sendIdentify(conn, tok); err != nil {
				return err
			}

		case 0: // Dispatch
			switch msg.Type {
			case "READY":
				host.SetChannelState(c.ID(), "running", "")
				host.LogChannel(c.ID(), "info", "QQ Bot 已上线 (READY)")
			case "C2C_MESSAGE_CREATE":
				go c.handleC2CMessage(ctx, msg.D)
			case "GROUP_AT_MESSAGE_CREATE":
				go c.handleGroupAtMessage(ctx, msg.D)
			case "MESSAGE_CREATE":
				go c.handleChannelMessage(ctx, msg.D)
			}
		}
	}
}

func (c *Channel) heartbeatLoop(ctx context.Context, conn *websocket.Conn, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.wsWrite.Lock()
			err := conn.WriteJSON(map[string]interface{}{
				"op": 1,
				"d":  c.lastSeq.Load(),
			})
			c.wsWrite.Unlock()
			if err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

func (c *Channel) sendIdentify(conn *websocket.Conn, tok string) error {
	const (
		intentPublicGuildMsgs = 1 << 30
		intentDirectMessage   = 1 << 12
		intentGroupAndC2C     = 1 << 25
	)
	payload := map[string]interface{}{
		"op": 2,
		"d": map[string]interface{}{
			"token":   "QQBot " + tok,
			"intents": intentPublicGuildMsgs | intentDirectMessage | intentGroupAndC2C,
			"shard":   []int{0, 1},
			"properties": map[string]string{
				"$os":      "linux",
				"$browser": "webos-bot-gateway",
				"$device":  "webos",
			},
		},
	}
	c.wsWrite.Lock()
	defer c.wsWrite.Unlock()
	return conn.WriteJSON(payload)
}

func (c *Channel) ensureToken(ctx context.Context, force bool) (string, error) {
	c.mu.RLock()
	tok := c.accessToken
	exp := c.tokenExpire
	c.mu.RUnlock()
	if !force && tok != "" && (exp == 0 || time.Now().Unix() < exp-60) {
		return tok, nil
	}

	body, _ := json.Marshal(map[string]string{
		"appId":        c.appID,
		"clientSecret": c.appSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, qqTokenAPI, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var r struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   string `json:"expires_in"`
		Message     string `json:"message"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.AccessToken == "" {
		return "", fmt.Errorf("获取 QQ AccessToken 失败: %s", string(raw))
	}
	var expTs int64
	if sec, err := strconv.ParseInt(r.ExpiresIn, 10, 64); err == nil && sec > 0 {
		expTs = time.Now().Unix() + sec
	}

	c.mu.Lock()
	c.accessToken = r.AccessToken
	c.tokenExpire = expTs
	c.mu.Unlock()
	return r.AccessToken, nil
}

func (c *Channel) fetchGateway(ctx context.Context, tok string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, qqAPIBase+"/gateway", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "QQBot "+tok)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.URL == "" {
		return "", fmt.Errorf("获取 QQ Gateway 失败: %s", string(raw))
	}
	return r.URL, nil
}

type qqAttachment struct {
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
}

func (c *Channel) handleC2CMessage(ctx context.Context, data json.RawMessage) {
	var msg struct {
		Author struct {
			ID string `json:"id"`
		} `json:"author"`
		Content     string         `json:"content"`
		Attachments []qqAttachment `json:"attachments"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Author.ID == "" {
		return
	}

	routeKey := "c2c:" + msg.Author.ID
	allowed, newlyAuthorized := c.host.AuthorizeOrCheck(c.ID(), msg.Author.ID)
	if newlyAuthorized {
		c.host.LogChannel(c.ID(), "info", "自动授权首个 QQ 用户: "+msg.Author.ID)
		_ = c.SendText(ctx, routeKey, "✅ 已自动授权，直接发消息即可开始对话。")
	}
	if !allowed {
		c.host.LogChannel(c.ID(), "warn", "拒绝未授权 QQ 用户: "+msg.Author.ID)
		_ = c.SendText(ctx, routeKey, fmt.Sprintf("🚫 未授权访问。\n\n你的 ID: %s", msg.Author.ID))
		return
	}

	c.dispatchInbound(ctx, routeKey, strings.TrimSpace(msg.Content), msg.Attachments)
}

func (c *Channel) handleGroupAtMessage(ctx context.Context, data json.RawMessage) {
	var msg struct {
		GroupID string         `json:"group_id"`
		Content string         `json:"content"`
		Attachments []qqAttachment `json:"attachments"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.GroupID == "" {
		return
	}
	text := stripQQAtMention(msg.Content)
	c.dispatchInbound(ctx, "group:"+msg.GroupID, text, msg.Attachments)
}

func (c *Channel) handleChannelMessage(ctx context.Context, data json.RawMessage) {
	var msg struct {
		ChannelID   string         `json:"channel_id"`
		Content     string         `json:"content"`
		Attachments []qqAttachment `json:"attachments"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.ChannelID == "" {
		return
	}
	text := stripQQAtMention(msg.Content)
	c.dispatchInbound(ctx, "channel:"+msg.ChannelID, text, msg.Attachments)
}

func (c *Channel) dispatchInbound(ctx context.Context, routeKey, text string, rawAtts []qqAttachment) {
	var attachments []gateway.InboundAttachment
	for _, att := range rawAtts {
		if att.URL == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, att.URL, nil)
		if err != nil {
			continue
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			c.host.LogChannel(c.ID(), "error", "下载 QQ 附件失败: "+err.Error())
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
		resp.Body.Close()
		if readErr == nil && len(data) > 0 {
			name := att.Filename
			if name == "" {
				name = "attachment.bin"
			}
			attachments = append(attachments, gateway.InboundAttachment{FileName: name, Data: data})
		}
	}

	if text == "" && len(attachments) == 0 {
		return
	}
	c.host.LogChannel(c.ID(), "info", fmt.Sprintf("[%s] 收到消息 (%d chars, %d files)", routeKey, len([]rune(text)), len(attachments)))
	if err := c.host.SubmitMessage(ctx, c.ID(), routeKey, text, attachments); err != nil {
		c.host.LogChannel(c.ID(), "error", "提交 AI 失败: "+err.Error())
		_ = c.SendText(ctx, routeKey, "AI 处理失败: "+err.Error())
	}
}

func (c *Channel) SendText(ctx context.Context, routeKey string, text string) error {
	tok, err := c.ensureToken(ctx, false)
	if err != nil {
		return err
	}

	endpoint, payload, err := c.buildTextTarget(routeKey, text)
	if err != nil {
		return err
	}
	return c.postQQAPI(ctx, tok, endpoint, payload)
}

func (c *Channel) buildTextTarget(routeKey, text string) (string, map[string]interface{}, error) {
	switch {
	case strings.HasPrefix(routeKey, "c2c:"):
		id := strings.TrimPrefix(routeKey, "c2c:")
		return qqAPIBase + "/v2/users/" + id + "/messages", map[string]interface{}{
			"markdown": map[string]interface{}{"content": text},
			"msg_type": 2,
			"msg_seq":  c.msgSeq.Add(1),
		}, nil
	case strings.HasPrefix(routeKey, "group:"):
		id := strings.TrimPrefix(routeKey, "group:")
		return qqAPIBase + "/v2/groups/" + id + "/messages", map[string]interface{}{
			"markdown": map[string]interface{}{"content": text},
			"msg_type": 2,
			"msg_seq":  c.msgSeq.Add(1),
		}, nil
	case strings.HasPrefix(routeKey, "channel:"):
		id := strings.TrimPrefix(routeKey, "channel:")
		return qqAPIBase + "/channels/" + id + "/messages", map[string]interface{}{
			"content": text,
		}, nil
	default:
		return "", nil, fmt.Errorf("invalid qq routeKey: %s", routeKey)
	}
}

func (c *Channel) SendMedia(ctx context.Context, routeKey string, media gateway.OutboundMedia) error {
	if strings.HasPrefix(routeKey, "channel:") {
		return c.SendText(ctx, routeKey, fmt.Sprintf("📎 %s %s", media.FileName, media.Caption))
	}

	tok, err := c.ensureToken(ctx, false)
	if err != nil {
		return err
	}

	fileType := 4 // file
	if strings.HasPrefix(media.MimeType, "image/") {
		fileType = 1
	} else if strings.HasPrefix(media.MimeType, "video/") {
		fileType = 2
	}

	var uploadURL, msgURL string
	switch {
	case strings.HasPrefix(routeKey, "c2c:"):
		id := strings.TrimPrefix(routeKey, "c2c:")
		uploadURL = qqAPIBase + "/v2/users/" + id + "/files"
		msgURL = qqAPIBase + "/v2/users/" + id + "/messages"
	case strings.HasPrefix(routeKey, "group:"):
		id := strings.TrimPrefix(routeKey, "group:")
		uploadURL = qqAPIBase + "/v2/groups/" + id + "/files"
		msgURL = qqAPIBase + "/v2/groups/" + id + "/messages"
	default:
		return fmt.Errorf("unsupported qq routeKey for media: %s", routeKey)
	}

	uploadPayload := map[string]interface{}{
		"file_type":    fileType,
		"srv_send_msg": false,
		"file_data":    base64.StdEncoding.EncodeToString(media.Data),
	}
	if fileType == 4 && media.FileName != "" {
		uploadPayload["file_name"] = media.FileName
	}

	bodyBytes, _ := json.Marshal(uploadPayload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "QQBot "+tok)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()

	var upResp struct {
		FileInfo string `json:"file_info"`
		Message  string `json:"message"`
	}
	if json.Unmarshal(raw, &upResp) != nil || upResp.FileInfo == "" {
		return fmt.Errorf("qq upload media failed: %s", string(raw))
	}

	msgPayload := map[string]interface{}{
		"msg_type": 7,
		"media":    map[string]string{"file_info": upResp.FileInfo},
		"msg_seq":  c.msgSeq.Add(1),
	}
	if media.Caption != "" {
		msgPayload["content"] = media.Caption
	}
	return c.postQQAPI(ctx, tok, msgURL, msgPayload)
}

func (c *Channel) postQQAPI(ctx context.Context, tok, endpoint string, payload interface{}) error {
	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "QQBot "+tok)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}

// stripQQAtMention removes full "<@!123456>" or "<@123456>" mention tags cleanly.
func stripQQAtMention(text string) string {
	for {
		start := strings.Index(text, "<@")
		if start < 0 {
			break
		}
		end := strings.IndexByte(text[start:], '>')
		if end < 0 {
			break
		}
		text = text[:start] + text[start+end+1:]
	}
	return strings.TrimSpace(text)
}
