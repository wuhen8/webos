package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"ai-bot-gateway/internal/gateway"
	"ai-bot-gateway/internal/webos"

	"github.com/gorilla/websocket"
)

const feishuBaseURL = "https://open.feishu.cn/open-apis"

// Channel implements the Feishu (Lark) Bot adapter using WebSocket protobuf long-connection.
type Channel struct {
	mu          sync.RWMutex
	host        *gateway.Manager
	appID       string
	appSecret   string
	httpClient  *http.Client
	cachedToken string
	botOpenID   string

	wsMu     sync.Mutex
	wsConn   *websocket.Conn
	wsWrite  sync.Mutex
	serviceID int32
}

func New() *Channel {
	return &Channel{}
}

func (c *Channel) ID() string          { return "feishu" }
func (c *Channel) DisplayName() string { return "飞书 (Feishu)" }
func (c *Channel) Description() string {
	return "通过飞书官方 WebSocket 长连接收发消息，无需公网 IP，原生支持 Markdown 卡片与图片/文件收发"
}

func (c *Channel) Fields() []gateway.ChannelFieldSchema {
	return []gateway.ChannelFieldSchema{
		{Key: "app_id", Label: "App ID", Type: "text", Placeholder: "cli_..."},
		{Key: "app_secret", Label: "App Secret", Type: "password", Placeholder: "App Secret"},
	}
}

func (c *Channel) ClientContext() webos.ClientContext {
	return webos.ClientContext{
		ID:           "bot-feishu",
		Platform:     "feishu",
		DisplayName:  "飞书 Bot",
		Capabilities: []string{"markdown", "code_blocks", "bold", "italic", "links", "images"},
		Constraints:  []string{"no_latex", "no_html"},
		SystemHint:   "当前用户通过飞书客户端对话，回复将渲染为飞书 Markdown 卡片。请使用标准 Markdown（支持列表、代码块、加粗、链接），避免 LaTeX 公式和原生 HTML。",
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
	c.cachedToken = ""
	c.mu.Unlock()

	_ = c.fetchBotInfo(ctx)

	wsURL, pingIntervalSec, err := c.fetchWSEndpoint(ctx)
	if err != nil {
		host.SetChannelState(c.ID(), "error", err.Error())
		return err
	}

	var serviceID int32
	if idx := strings.Index(wsURL, "service_id="); idx >= 0 {
		s := wsURL[idx+11:]
		if end := strings.IndexAny(s, "&# "); end > 0 {
			s = s[:end]
		}
		if v, err := strconv.Atoi(s); err == nil {
			serviceID = int32(v)
		}
	}

	dialer := host.WebSocketDialerForChannel(cfg, 15*time.Second)
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		host.SetChannelState(c.ID(), "error", err.Error())
		return fmt.Errorf("feishu ws dial: %w", err)
	}
	defer conn.Close()

	c.wsMu.Lock()
	c.wsConn = conn
	c.serviceID = serviceID
	c.wsMu.Unlock()
	defer func() {
		c.wsMu.Lock()
		c.wsConn = nil
		c.wsMu.Unlock()
	}()

	host.SetChannelState(c.ID(), "running", "")
	host.LogChannel(c.ID(), "info", "飞书 WebSocket 长连接已建立")

	if pingIntervalSec <= 0 {
		pingIntervalSec = 120
	}

	stopCh := make(chan struct{})
	defer close(stopCh)

	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stopCh:
		}
	}()

	go func() {
		ticker := time.NewTicker(time.Duration(pingIntervalSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
				c.wsWrite.Lock()
				err := conn.WriteMessage(websocket.BinaryMessage, newPingFrame(serviceID))
				c.wsWrite.Unlock()
				if err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if msgType == websocket.BinaryMessage {
			c.handleBinaryFrame(ctx, conn, data)
		}
	}
}

func (c *Channel) fetchWSEndpoint(ctx context.Context) (string, int, error) {
	body, _ := json.Marshal(map[string]string{
		"AppID":     c.appID,
		"AppSecret": c.appSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://open.feishu.cn/callback/ws/endpoint", bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("locale", "zh")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data *struct {
			URL          string `json:"URL"`
			ClientConfig *struct {
				PingInterval int `json:"PingInterval"`
			} `json:"ClientConfig"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Code != 0 || r.Data == nil || r.Data.URL == "" {
		return "", 0, fmt.Errorf("获取飞书 WS 地址失败: code=%d msg=%s", r.Code, r.Msg)
	}
	ping := 120
	if r.Data.ClientConfig != nil && r.Data.ClientConfig.PingInterval > 0 {
		ping = r.Data.ClientConfig.PingInterval
	}
	return r.Data.URL, ping, nil
}

func (c *Channel) getToken(ctx context.Context, forceRefresh bool) (string, error) {
	c.mu.RLock()
	tok := c.cachedToken
	c.mu.RUnlock()
	if tok != "" && !forceRefresh {
		return tok, nil
	}

	body, _ := json.Marshal(map[string]string{
		"app_id":     c.appID,
		"app_secret": c.appSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, feishuBaseURL+"/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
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
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
		TenantAccessToken string `json:"tenant_access_token"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Code != 0 || r.TenantAccessToken == "" {
		return "", fmt.Errorf("获取飞书 token 失败: %s", r.Msg)
	}
	c.mu.Lock()
	c.cachedToken = r.TenantAccessToken
	c.mu.Unlock()
	return r.TenantAccessToken, nil
}

func (c *Channel) fetchBotInfo(ctx context.Context) error {
	tok, err := c.getToken(ctx, false)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feishuBaseURL+"/bot/v3/info", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		Code int `json:"code"`
		Bot  struct {
			OpenID string `json:"open_id"`
		} `json:"bot"`
	}
	if json.Unmarshal(raw, &r) == nil && r.Code == 0 && r.Bot.OpenID != "" {
		c.mu.Lock()
		c.botOpenID = r.Bot.OpenID
		c.mu.Unlock()
	}
	return nil
}

func (c *Channel) handleBinaryFrame(ctx context.Context, conn *websocket.Conn, raw []byte) {
	frame, err := unmarshalFrame(raw)
	if err != nil {
		return
	}
	if frame.Method != 1 {
		return
	}

	msgType := headersGet(frame.Headers, "type")
	c.sendFrameACK(conn, frame, 200)

	if msgType != "event" || len(frame.Payload) == 0 {
		return
	}

	var event struct {
		Header struct {
			EventType string `json:"event_type"`
		} `json:"header"`
		Event json.RawMessage `json:"event"`
	}
	if json.Unmarshal(frame.Payload, &event) != nil {
		return
	}
	if event.Header.EventType == "im.message.receive_v1" {
		go c.handleIMMessage(ctx, event.Event)
	}
}

func (c *Channel) sendFrameACK(conn *websocket.Conn, original pbFrame, statusCode int) {
	respFrame := pbFrame{
		SeqID:   original.SeqID,
		LogID:   original.LogID,
		Service: original.Service,
		Method:  original.Method,
		Headers: original.Headers,
		Payload: []byte(fmt.Sprintf(`{"code":%d}`, statusCode)),
	}
	c.wsWrite.Lock()
	_ = conn.WriteMessage(websocket.BinaryMessage, respFrame.marshal())
	c.wsWrite.Unlock()
}

func (c *Channel) handleIMMessage(ctx context.Context, eventData json.RawMessage) {
	var ev struct {
		Sender struct {
			SenderID struct {
				OpenID string `json:"open_id"`
			} `json:"sender_id"`
			SenderType string `json:"sender_type"`
		} `json:"sender"`
		Message struct {
			MessageID   string `json:"message_id"`
			ChatID      string `json:"chat_id"`
			MessageType string `json:"message_type"`
			Content     string `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(eventData, &ev) != nil {
		return
	}
	if ev.Sender.SenderType == "app" {
		return
	}
	c.mu.RLock()
	botID := c.botOpenID
	c.mu.RUnlock()
	if botID != "" && ev.Sender.SenderID.OpenID == botID {
		return
	}

	chatID := strings.TrimSpace(ev.Message.ChatID)
	if chatID == "" {
		return
	}

	allowed, newlyAuthorized := c.host.AuthorizeOrCheck(c.ID(), chatID)
	if newlyAuthorized {
		c.host.LogChannel(c.ID(), "info", "自动授权首个飞书会话: "+chatID)
		_ = c.SendText(ctx, chatID, fmt.Sprintf("✅ 已自动授权。\n\n你的 Chat ID: %s\n\n直接发消息即可开始对话。", chatID))
	}
	if !allowed {
		c.host.LogChannel(c.ID(), "warn", "拒绝未授权飞书会话: "+chatID)
		_ = c.SendText(ctx, chatID, fmt.Sprintf("🚫 未授权访问。\n\n你的 Chat ID: %s\n\n请联系管理员将此 ID 添加到网关白名单。", chatID))
		return
	}

	var text string
	var attachments []gateway.InboundAttachment

	switch ev.Message.MessageType {
	case "text":
		var content struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(ev.Message.Content), &content) == nil {
			text = stripFeishuAtMention(content.Text)
		}
	case "image":
		var content struct {
			ImageKey string `json:"image_key"`
		}
		if json.Unmarshal([]byte(ev.Message.Content), &content) == nil && content.ImageKey != "" {
			if data, err := c.downloadResource(ctx, ev.Message.MessageID, content.ImageKey, "image"); err == nil {
				attachments = append(attachments, gateway.InboundAttachment{FileName: content.ImageKey + ".png", Data: data})
			} else {
				c.host.LogChannel(c.ID(), "error", "下载飞书图片失败: "+err.Error())
			}
		}
	case "file", "audio", "video", "media":
		var content struct {
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		}
		if json.Unmarshal([]byte(ev.Message.Content), &content) == nil && content.FileKey != "" {
			name := content.FileName
			if name == "" {
				name = content.FileKey
			}
			if data, err := c.downloadResource(ctx, ev.Message.MessageID, content.FileKey, "file"); err == nil {
				attachments = append(attachments, gateway.InboundAttachment{FileName: name, Data: data})
			} else {
				c.host.LogChannel(c.ID(), "error", "下载飞书文件失败: "+err.Error())
			}
		}
	default:
		return
	}

	if text == "" && len(attachments) == 0 {
		return
	}

	c.host.LogChannel(c.ID(), "info", fmt.Sprintf("[%s] 收到消息 (%d chars, %d files)", chatID, len([]rune(text)), len(attachments)))
	if err := c.host.SubmitMessage(ctx, c.ID(), chatID, text, attachments); err != nil {
		c.host.LogChannel(c.ID(), "error", "提交 AI 失败: "+err.Error())
		_ = c.SendText(ctx, chatID, "AI 处理失败: "+err.Error())
	}
}

func (c *Channel) downloadResource(ctx context.Context, messageID, fileKey, resType string) ([]byte, error) {
	tok, err := c.getToken(ctx, false)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/im/v1/messages/%s/resources/%s?type=%s", feishuBaseURL, messageID, fileKey, resType)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 50<<20))
}

func (c *Channel) SendText(ctx context.Context, routeKey string, text string) error {
	card := map[string]interface{}{
		"elements": []interface{}{
			map[string]interface{}{
				"tag":     "markdown",
				"content": text,
			},
		},
	}
	cardJSON, _ := json.Marshal(card)
	return c.sendMessagePayload(ctx, routeKey, "interactive", string(cardJSON))
}

func (c *Channel) SendMedia(ctx context.Context, routeKey string, media gateway.OutboundMedia) error {
	if strings.HasPrefix(media.MimeType, "image/") {
		key, err := c.uploadImage(ctx, media.FileName, media.Data)
		if err != nil {
			return err
		}
		contentJSON, _ := json.Marshal(map[string]string{"image_key": key})
		if err := c.sendMessagePayload(ctx, routeKey, "image", string(contentJSON)); err != nil {
			return err
		}
		if media.Caption != "" {
			return c.SendText(ctx, routeKey, media.Caption)
		}
		return nil
	}

	key, err := c.uploadFile(ctx, media.FileName, media.Data)
	if err != nil {
		return err
	}
	contentJSON, _ := json.Marshal(map[string]string{"file_key": key})
	if err := c.sendMessagePayload(ctx, routeKey, "file", string(contentJSON)); err != nil {
		return err
	}
	if media.Caption != "" {
		return c.SendText(ctx, routeKey, media.Caption)
	}
	return nil
}

func (c *Channel) sendMessagePayload(ctx context.Context, chatID, msgType, content string) error {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.getToken(ctx, attempt > 0)
		if err != nil {
			return err
		}
		bodyBytes, _ := json.Marshal(map[string]string{
			"receive_id": chatID,
			"msg_type":   msgType,
			"content":    content,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, feishuBaseURL+"/im/v1/messages?receive_id_type=chat_id", bytes.NewReader(bodyBytes))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set("Authorization", "Bearer "+tok)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()

		var r struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if json.Unmarshal(raw, &r) == nil && r.Code == 0 {
			return nil
		}
		if r.Code == 99991663 || r.Code == 99991664 {
			continue
		}
		return fmt.Errorf("feishu send (%d): %s", r.Code, r.Msg)
	}
	return fmt.Errorf("feishu token expired")
}

func (c *Channel) uploadImage(ctx context.Context, filename string, data []byte) (string, error) {
	tok, err := c.getToken(ctx, false)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("image_type", "message")
	part, err := writer.CreateFormFile("image", filename)
	if err != nil {
		return "", err
	}
	_, _ = part.Write(data)
	_ = writer.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, feishuBaseURL+"/im/v1/images", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ImageKey string `json:"image_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Code != 0 || r.Data.ImageKey == "" {
		return "", fmt.Errorf("upload image failed: %s", r.Msg)
	}
	return r.Data.ImageKey, nil
}

func (c *Channel) uploadFile(ctx context.Context, filename string, data []byte) (string, error) {
	tok, err := c.getToken(ctx, false)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("file_type", "stream")
	_ = writer.WriteField("file_name", filename)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	_, _ = part.Write(data)
	_ = writer.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, feishuBaseURL+"/im/v1/files", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			FileKey string `json:"file_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Code != 0 || r.Data.FileKey == "" {
		return "", fmt.Errorf("upload file failed: %s", r.Msg)
	}
	return r.Data.FileKey, nil
}

func stripFeishuAtMention(text string) string {
	for strings.Contains(text, "@_user_") {
		start := strings.Index(text, "@_user_")
		end := start + 7
		for end < len(text) && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		text = text[:start] + text[end:]
	}
	return strings.TrimSpace(text)
}
