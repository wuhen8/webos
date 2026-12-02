package weixin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ai-bot-gateway/internal/gateway"
	"ai-bot-gateway/internal/webos"
	"github.com/skip2/go-qrcode"
)

const (
	defaultBaseURL    = "https://ilinkai.weixin.qq.com"
	defaultCDNBaseURL = "https://novac2c.cdn.weixin.qq.com/c2c"
)

// Channel implements the Weixin iLink Bot adapter with UI QR login + AES media support.
type Channel struct {
	mu           sync.RWMutex
	host         *gateway.Manager
	httpClient   *http.Client
	baseURL      string
	loginBaseURL string
	cdnBaseURL   string
	botToken     string
	botType      string
	routeTag     string
	syncBuf      string

	qrMu          sync.RWMutex
	qrCode        string
	qrImgContent  string
	qrDataURL     string
	qrStatus      string // idle | wait | scaned | confirmed | expired | error
	qrError       string
	sendSeq       atomic.Int64
}

func New() *Channel {
	return &Channel{
		qrStatus: "idle",
	}
}

func (c *Channel) ID() string          { return "weixin" }
func (c *Channel) DisplayName() string { return "微信 (iLink)" }
func (c *Channel) Description() string {
	return "通过微信 iLink 长轮询协议接入，支持界面直接扫码登录与加密媒体文件收发"
}

func (c *Channel) Fields() []gateway.ChannelFieldSchema {
	return []gateway.ChannelFieldSchema{
		{Key: "bot_token", Label: "Bot Token (可扫码自动获取)", Type: "password", Placeholder: "留空后点击下方扫码登录自动填入"},
		{Key: "base_url", Label: "Base URL", Type: "text", Placeholder: defaultBaseURL},
		{Key: "login_base_url", Label: "Login Base URL", Type: "text", Placeholder: defaultBaseURL},
		{Key: "cdn_base_url", Label: "CDN Base URL", Type: "text", Placeholder: defaultCDNBaseURL},
		{Key: "bot_type", Label: "Bot Type", Type: "text", Placeholder: "3"},
		{Key: "route_tag", Label: "Route Tag (可选)", Type: "text", Placeholder: ""},
	}
}

func (c *Channel) ClientContext() webos.ClientContext {
	return webos.ClientContext{
		ID:           "bot-weixin",
		Platform:     "weixin",
		DisplayName:  "微信 Bot",
		Capabilities: []string{"markdown_basic", "code_blocks", "bold", "italic", "links"},
		Constraints:  []string{"no_latex", "no_images_inline"},
		SystemHint:   "当前用户通过微信客户端对话。请使用精炼的纯文本或简单 Markdown，避免复杂表格、LaTeX 与 HTML。",
	}
}

func (c *Channel) StatusExtra() map[string]interface{} {
	c.qrMu.RLock()
	defer c.qrMu.RUnlock()
	return map[string]interface{}{
		"qrStatus":     c.qrStatus,
		"qrCode":       c.qrCode,
		"qrImgContent": c.qrImgContent,
		"qrDataURL":    c.qrDataURL,
		"qrError":      c.qrError,
	}
}

func (c *Channel) SetHost(host *gateway.Manager) {
	c.mu.Lock()
	c.host = host
	c.mu.Unlock()
}

func (c *Channel) HandleAction(ctx context.Context, action string, payload json.RawMessage) (interface{}, error) {
	switch action {
	case "qr_start":
		c.mu.RLock()
		host := c.host
		c.mu.RUnlock()
		if host != nil {
			if cfg, ok := host.GetChannelConfig(c.ID()); ok {
				c.applyConfig(cfg, host)
			}
		}
		if err := c.fetchAndPollQR(ctx); err != nil {
			return nil, err
		}
		return c.StatusExtra(), nil
	default:
		return nil, fmt.Errorf("unknown action: %s", action)
	}
}

func (c *Channel) applyConfig(cfg gateway.ChannelConfig, host *gateway.Manager) {
	baseURL := strings.TrimSpace(cfg.Settings["base_url"])
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	loginBaseURL := strings.TrimSpace(cfg.Settings["login_base_url"])
	if loginBaseURL == "" {
		loginBaseURL = baseURL
	}
	cdnBaseURL := strings.TrimSpace(cfg.Settings["cdn_base_url"])
	if cdnBaseURL == "" {
		cdnBaseURL = defaultCDNBaseURL
	}
	botType := strings.TrimSpace(cfg.Settings["bot_type"])
	if botType == "" {
		botType = "3"
	}

	c.mu.Lock()
	c.host = host
	c.httpClient = host.HTTPClientForChannel(cfg, 45*time.Second)
	c.baseURL = strings.TrimRight(baseURL, "/")
	c.loginBaseURL = strings.TrimRight(loginBaseURL, "/")
	c.cdnBaseURL = strings.TrimRight(cdnBaseURL, "/")
	c.botToken = strings.TrimSpace(cfg.Settings["bot_token"])
	c.botType = botType
	c.routeTag = strings.TrimSpace(cfg.Settings["route_tag"])
	c.syncBuf = host.GetKV("weixin_sync_buf")
	c.mu.Unlock()
}

func (c *Channel) Start(ctx context.Context, cfg gateway.ChannelConfig, host *gateway.Manager) error {
	c.applyConfig(cfg, host)

	c.mu.RLock()
	tok := c.botToken
	c.mu.RUnlock()

	if tok == "" {
		host.SetChannelState(c.ID(), "starting", "等待微信扫码登录")
		c.qrMu.RLock()
		activeQR := c.qrCode != "" && (c.qrStatus == "wait" || c.qrStatus == "scaned")
		c.qrMu.RUnlock()
		if !activeQR {
			host.LogChannel(c.ID(), "info", "未配置 bot_token，正在自动获取登录二维码...")
			if err := c.fetchAndPollQR(ctx); err != nil {
				host.SetChannelState(c.ID(), "error", err.Error())
				return err
			}
		} else {
			host.LogChannel(c.ID(), "info", "继续等待当前微信登录二维码扫码确认...")
		}
		// Wait until QR login completes or ctx is cancelled
		for {
			c.mu.RLock()
			tok = c.botToken
			c.mu.RUnlock()
			if tok != "" {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}

	host.SetChannelState(c.ID(), "running", "")
	host.LogChannel(c.ID(), "info", "微信 iLink 长轮询已启动")

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := c.pollOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			host.LogChannel(c.ID(), "warn", "微信轮询异常: "+err.Error())
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	}
}

func (c *Channel) fetchAndPollQR(ctx context.Context) error {
	c.mu.RLock()
	loginBase := c.loginBaseURL
	botType := c.botType
	client := c.httpClient
	host := c.host
	c.mu.RUnlock()

	if loginBase == "" {
		loginBase = defaultBaseURL
	}
	if botType == "" {
		botType = "3"
	}
	if client == nil {
		if host != nil {
			client = host.HTTPClientForChannel(gateway.ChannelConfig{ProxyMode: gateway.ProxyModeDirect}, 30*time.Second)
		} else {
			client = &http.Client{Timeout: 30 * time.Second}
		}
	}

	endpoint := loginBase + "/ilink/bot/get_bot_qrcode?bot_type=" + url.QueryEscape(botType)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	for k, v := range c.buildHeaders(false) {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var qr struct {
		QRCode           string `json:"qrcode"`
		QRCodeImgContent string `json:"qrcode_img_content"`
	}
	if err := json.Unmarshal(raw, &qr); err != nil || (qr.QRCode == "" && qr.QRCodeImgContent == "") {
		return fmt.Errorf("获取微信二维码失败: %s", string(raw))
	}

	qrText := strings.TrimSpace(qr.QRCodeImgContent)
	if qrText == "" {
		qrText = strings.TrimSpace(qr.QRCode)
	}
	var qrDataURL string
	if qrText != "" {
		if pngBytes, err := qrcode.Encode(qrText, qrcode.Medium, 220); err == nil {
			qrDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
		}
	}

	c.qrMu.Lock()
	c.qrCode = qr.QRCode
	c.qrImgContent = qr.QRCodeImgContent
	c.qrDataURL = qrDataURL
	c.qrStatus = "wait"
	c.qrError = ""
	c.qrMu.Unlock()

	if host != nil {
		host.LogChannel(c.ID(), "info", "微信登录二维码已生成，请在界面扫码确认")
	}

	go c.pollQRStatusLoop(qr.QRCode)
	return nil
}

func (c *Channel) pollQRStatusLoop(qrcode string) {
	deadline := time.Now().Add(5 * time.Minute)
	lastReportedStatus := ""
	lastWarn := ""
	for time.Now().Before(deadline) {
		c.qrMu.RLock()
		curQR := c.qrCode
		c.qrMu.RUnlock()
		if curQR != qrcode {
			return
		}

		c.mu.RLock()
		loginBase := c.loginBaseURL
		client := c.httpClient
		host := c.host
		c.mu.RUnlock()
		if loginBase == "" {
			loginBase = defaultBaseURL
		}
		if client == nil {
			if host != nil {
				client = host.HTTPClientForChannel(gateway.ChannelConfig{ProxyMode: gateway.ProxyModeDirect}, 45*time.Second)
			} else {
				client = &http.Client{Timeout: 45 * time.Second}
			}
		}

		endpoint := loginBase + "/ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(qrcode)
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			time.Sleep(2 * time.Second)
			continue
		}
		for k, v := range c.buildHeaders(false) {
			req.Header.Set(k, v)
		}
		req.Header.Set("iLink-App-ClientVersion", "1")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			if host != nil && err.Error() != lastWarn {
				lastWarn = err.Error()
				host.LogChannel(c.ID(), "warn", "查询微信扫码状态重试: "+err.Error())
			}
			time.Sleep(2 * time.Second)
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()

		var st struct {
			Status      string `json:"status"`
			BotToken    string `json:"bot_token"`
			BaseURL     string `json:"baseurl"`
			ILinkUserID string `json:"ilink_user_id"`
			ErrCode     int    `json:"errcode"`
			ErrMsg      string `json:"errmsg"`
		}
		if err := json.Unmarshal(raw, &st); err != nil || st.Status == "" {
			msg := fmt.Sprintf("扫码状态响应异常 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
			if host != nil && msg != lastWarn {
				lastWarn = msg
				host.LogChannel(c.ID(), "warn", msg)
			}
			time.Sleep(2 * time.Second)
			continue
		}
		lastWarn = ""

		c.qrMu.Lock()
		c.qrStatus = st.Status
		c.qrMu.Unlock()

		if st.Status != lastReportedStatus && host != nil {
			lastReportedStatus = st.Status
			switch st.Status {
			case "scaned":
				host.LogChannel(c.ID(), "info", "已扫描微信二维码，请在手机微信中点击确认登录...")
			case "expired":
				host.LogChannel(c.ID(), "warn", "微信登录二维码已过期，请点击重新生成")
			}
		}

		switch st.Status {
		case "confirmed":
			if st.BotToken == "" {
				c.qrMu.Lock()
				c.qrError = "扫码已确认，但未返回 bot_token"
				c.qrMu.Unlock()
				if host != nil {
					host.LogChannel(c.ID(), "error", "微信扫码已确认但未返回 bot_token")
				}
				return
			}
			c.mu.Lock()
			c.botToken = strings.TrimSpace(st.BotToken)
			if strings.TrimSpace(st.BaseURL) != "" {
				c.baseURL = strings.TrimRight(strings.TrimSpace(st.BaseURL), "/")
			}
			c.mu.Unlock()

			c.qrMu.Lock()
			c.qrError = ""
			c.qrMu.Unlock()

			updates := map[string]string{"bot_token": strings.TrimSpace(st.BotToken)}
			if strings.TrimSpace(st.BaseURL) != "" {
				updates["base_url"] = strings.TrimRight(strings.TrimSpace(st.BaseURL), "/")
			}
			if host != nil {
				en := true
				_ = host.UpdateChannelSettings(c.ID(), updates, &en)
				if st.ILinkUserID != "" {
					_, _ = host.AuthorizeOrCheck(c.ID(), st.ILinkUserID)
				}
				host.LogChannel(c.ID(), "info", "微信扫码登录成功，Token 已自动保存，正在启动通道...")
				if err := host.StartChannel(c.ID()); err != nil {
					host.LogChannel(c.ID(), "error", "扫码后自动启动微信通道失败: "+err.Error())
				}
			}
			return
		case "expired":
			c.qrMu.Lock()
			c.qrError = "二维码已过期，请重新生成"
			c.qrMu.Unlock()
			return
		}
		time.Sleep(1500 * time.Millisecond)
	}

	c.qrMu.Lock()
	if c.qrCode == qrcode && c.qrStatus != "confirmed" {
		c.qrStatus = "expired"
		c.qrError = "二维码已过期，请重新生成"
	}
	c.qrMu.Unlock()
}

func (c *Channel) buildHeaders(includeJSON bool) map[string]string {
	uin := make([]byte, 4)
	if _, err := rand.Read(uin); err != nil {
		binary.BigEndian.PutUint32(uin, 12345678)
	}
	headers := map[string]string{
		"AuthorizationType": "ilink_bot_token",
		"X-WECHAT-UIN":      base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%d", binary.BigEndian.Uint32(uin)))),
	}
	if includeJSON {
		headers["Content-Type"] = "application/json"
	}
	c.mu.RLock()
	tok := c.botToken
	tag := c.routeTag
	c.mu.RUnlock()
	if tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	if tag != "" {
		headers["SKRouteTag"] = tag
	}
	return headers
}

type wxCDNMedia struct {
	EncryptQueryParam string `json:"encrypt_query_param"`
	AESKey            string `json:"aes_key"`
	EncryptType       int    `json:"encrypt_type"`
	URL               string `json:"url"`
}

type wxMessage struct {
	FromUserID   string `json:"from_user_id"`
	ContextToken string `json:"context_token"`
	ItemList     []struct {
		Type      int `json:"type"`
		TextItem  *struct{ Text string `json:"text"` } `json:"text_item,omitempty"`
		ImageItem *struct{ Media *wxCDNMedia `json:"media,omitempty"` } `json:"image_item,omitempty"`
		FileItem  *struct {
			Media    *wxCDNMedia `json:"media,omitempty"`
			FileName string      `json:"file_name,omitempty"`
		} `json:"file_item,omitempty"`
		VoiceItem *struct {
			Media *wxCDNMedia `json:"media,omitempty"`
			Text  string      `json:"text,omitempty"`
		} `json:"voice_item,omitempty"`
		VideoItem *struct{ Media *wxCDNMedia `json:"media,omitempty"` } `json:"video_item,omitempty"`
	} `json:"item_list"`
}

func (c *Channel) pollOnce(ctx context.Context) error {
	c.mu.RLock()
	baseURL := c.baseURL
	syncBuf := c.syncBuf
	client := c.httpClient
	c.mu.RUnlock()

	body, _ := json.Marshal(map[string]interface{}{
		"get_updates_buf": syncBuf,
		"base_info":       map[string]string{"channel_version": "webos-bot-gateway/1.0.0"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/ilink/bot/getupdates", bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range c.buildHeaders(true) {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))

	var parsed struct {
		Ret           int         `json:"ret"`
		ErrCode       int         `json:"errcode"`
		ErrMsg        string      `json:"errmsg"`
		Msgs          []wxMessage `json:"msgs"`
		GetUpdatesBuf string      `json:"get_updates_buf"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	if parsed.Ret != 0 || parsed.ErrCode != 0 {
		return fmt.Errorf("getupdates ret=%d errcode=%d errmsg=%s", parsed.Ret, parsed.ErrCode, parsed.ErrMsg)
	}

	if parsed.GetUpdatesBuf != "" && parsed.GetUpdatesBuf != syncBuf {
		c.mu.Lock()
		c.syncBuf = parsed.GetUpdatesBuf
		c.mu.Unlock()
		c.host.SetKV("weixin_sync_buf", parsed.GetUpdatesBuf)
	}

	for _, msg := range parsed.Msgs {
		c.handleInbound(ctx, msg)
	}
	return nil
}

func (c *Channel) handleInbound(ctx context.Context, msg wxMessage) {
	uid := strings.TrimSpace(msg.FromUserID)
	if uid == "" {
		return
	}
	if strings.TrimSpace(msg.ContextToken) != "" {
		c.host.SetKV("wx_ctx:"+uid, strings.TrimSpace(msg.ContextToken))
	}

	allowed, newlyAuthorized := c.host.AuthorizeOrCheck(c.ID(), uid)
	if newlyAuthorized {
		c.host.LogChannel(c.ID(), "info", "自动授权首个微信用户: "+uid)
		_ = c.SendText(ctx, uid, "✅ 已自动授权，直接发消息即可开始对话。")
	}
	if !allowed {
		c.host.LogChannel(c.ID(), "warn", "拒绝未授权微信用户: "+uid)
		_ = c.SendText(ctx, uid, "🚫 未授权访问，请联系管理员。")
		return
	}

	var textParts []string
	var attachments []gateway.InboundAttachment
	for _, item := range msg.ItemList {
		switch item.Type {
		case 1:
			if item.TextItem != nil && item.TextItem.Text != "" {
				textParts = append(textParts, item.TextItem.Text)
			}
		case 3:
			if item.VoiceItem != nil && item.VoiceItem.Text != "" {
				textParts = append(textParts, item.VoiceItem.Text)
			} else if item.VoiceItem != nil && item.VoiceItem.Media != nil {
				if data, err := c.downloadCDNMedia(ctx, item.VoiceItem.Media); err == nil {
					attachments = append(attachments, gateway.InboundAttachment{FileName: "voice.silk", Data: data})
				}
			}
		case 2:
			if item.ImageItem != nil && item.ImageItem.Media != nil {
				if data, err := c.downloadCDNMedia(ctx, item.ImageItem.Media); err == nil {
					attachments = append(attachments, gateway.InboundAttachment{FileName: "image.jpg", Data: data})
				}
			}
		case 4:
			if item.FileItem != nil && item.FileItem.Media != nil {
				name := item.FileItem.FileName
				if name == "" {
					name = "file.bin"
				}
				if data, err := c.downloadCDNMedia(ctx, item.FileItem.Media); err == nil {
					attachments = append(attachments, gateway.InboundAttachment{FileName: name, Data: data})
				}
			}
		case 5:
			if item.VideoItem != nil && item.VideoItem.Media != nil {
				if data, err := c.downloadCDNMedia(ctx, item.VideoItem.Media); err == nil {
					attachments = append(attachments, gateway.InboundAttachment{FileName: "video.mp4", Data: data})
				}
			}
		}
	}

	text := strings.TrimSpace(strings.Join(textParts, "\n"))
	if text == "" && len(attachments) == 0 {
		return
	}
	c.host.LogChannel(c.ID(), "info", fmt.Sprintf("[%s] 收到消息 (%d chars, %d files)", uid, len([]rune(text)), len(attachments)))
	go func() {
		if err := c.host.SubmitMessage(context.Background(), c.ID(), uid, text, attachments); err != nil {
			c.host.LogChannel(c.ID(), "error", "提交 AI 失败: "+err.Error())
			_ = c.SendText(context.Background(), uid, "AI 处理失败: "+err.Error())
		}
	}()
}

func (c *Channel) downloadCDNMedia(ctx context.Context, media *wxCDNMedia) ([]byte, error) {
	if media == nil {
		return nil, fmt.Errorf("empty media")
	}
	dlURL := strings.TrimSpace(media.URL)
	if dlURL == "" && strings.TrimSpace(media.EncryptQueryParam) != "" {
		dlURL = c.cdnBaseURL + "/download?encrypted_query_param=" + url.QueryEscape(strings.TrimSpace(media.EncryptQueryParam))
	}
	if dlURL == "" {
		return nil, fmt.Errorf("empty media url")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cdn download HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(media.AESKey) == "" {
		return raw, nil
	}
	aesKeyHex := decodeWeixinAESKey(media.AESKey)
	return decryptAES128ECB(raw, aesKeyHex)
}

func decodeWeixinAESKey(rawKey string) string {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" {
		return ""
	}
	if decoded, err := base64.StdEncoding.DecodeString(rawKey); err == nil {
		if len(decoded) == 16 {
			return hex.EncodeToString(decoded)
		}
		if len(decoded) == 32 {
			return string(decoded)
		}
	}
	return rawKey
}

func (c *Channel) SendText(ctx context.Context, routeKey string, text string) error {
	return c.sendItems(ctx, routeKey, []map[string]interface{}{
		{
			"type":      1,
			"text_item": map[string]string{"text": text},
		},
	})
}

func (c *Channel) SendMedia(ctx context.Context, routeKey string, media gateway.OutboundMedia) error {
	mediaType := 3
	if strings.HasPrefix(media.MimeType, "image/") {
		mediaType = 1
	} else if strings.HasPrefix(media.MimeType, "video/") {
		mediaType = 2
	}

	meta, err := prepareUploadBytes(media.Data)
	if err != nil {
		return err
	}

	uploadParam, err := c.getUploadURL(ctx, meta, mediaType, routeKey)
	if err != nil {
		return err
	}

	cdnUploadURL := c.cdnBaseURL + "/upload?encrypted_query_param=" + url.QueryEscape(uploadParam) + "&filekey=" + url.QueryEscape(meta.FileKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cdnUploadURL, bytes.NewReader(meta.Ciphertext))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("cdn upload HTTP %d", resp.StatusCode)
	}
	downloadParam := resp.Header.Get("x-encrypted-param")
	if downloadParam == "" {
		return fmt.Errorf("missing x-encrypted-param header")
	}

	items := []map[string]interface{}{}
	if strings.TrimSpace(media.Caption) != "" {
		items = append(items, map[string]interface{}{
			"type":      1,
			"text_item": map[string]string{"text": media.Caption},
		})
	}
	mediaObj := map[string]interface{}{
		"encrypt_query_param": downloadParam,
		"aes_key":             base64.StdEncoding.EncodeToString([]byte(meta.AESKey)),
		"encrypt_type":        1,
	}
	switch mediaType {
	case 1:
		items = append(items, map[string]interface{}{
			"type":       2,
			"image_item": map[string]interface{}{"media": mediaObj, "mid_size": meta.FileSize},
		})
	case 2:
		items = append(items, map[string]interface{}{
			"type":       5,
			"video_item": map[string]interface{}{"media": mediaObj, "video_size": meta.FileSize},
		})
	default:
		items = append(items, map[string]interface{}{
			"type": 4,
			"file_item": map[string]interface{}{
				"media":     mediaObj,
				"file_name": media.FileName,
				"len":       fmt.Sprintf("%d", meta.RawSize),
			},
		})
	}
	return c.sendItems(ctx, routeKey, items)
}

func (c *Channel) getUploadURL(ctx context.Context, meta uploadMeta, mediaType int, toUserID string) (string, error) {
	body, _ := json.Marshal(map[string]interface{}{
		"filekey":       meta.FileKey,
		"media_type":    mediaType,
		"to_user_id":    toUserID,
		"rawsize":       meta.RawSize,
		"rawfilemd5":    meta.RawFileMD5,
		"filesize":      meta.FileSize,
		"no_need_thumb": true,
		"aeskey":        meta.AESKey,
		"base_info":     map[string]string{"channel_version": "webos-bot-gateway/1.0.0"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/ilink/bot/getuploadurl", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	for k, v := range c.buildHeaders(true) {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		UploadParam string `json:"upload_param"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.UploadParam == "" {
		return "", fmt.Errorf("getuploadurl failed: %s", string(raw))
	}
	return parsed.UploadParam, nil
}

func (c *Channel) sendItems(ctx context.Context, toUserID string, items []map[string]interface{}) error {
	ctxTok := c.host.GetKV("wx_ctx:" + toUserID)
	msgBody := map[string]interface{}{
		"from_user_id":  "",
		"to_user_id":    toUserID,
		"client_id":     fmt.Sprintf("webos-wx:%d-%d", time.Now().UnixMilli(), c.sendSeq.Add(1)),
		"message_type":  2,
		"message_state": 2,
		"item_list":     items,
	}
	if ctxTok != "" {
		msgBody["context_token"] = ctxTok
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"msg":       msgBody,
		"base_info": map[string]string{"channel_version": "webos-bot-gateway/1.0.0"},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/ilink/bot/sendmessage", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	for k, v := range c.buildHeaders(true) {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		Ret     int    `json:"ret"`
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(raw, &parsed) == nil && (parsed.Ret != 0 || parsed.ErrCode != 0 || parsed.Error != "") {
		return fmt.Errorf("weixin sendmessage: ret=%d errcode=%d %s %s", parsed.Ret, parsed.ErrCode, parsed.ErrMsg, parsed.Error)
	}
	return nil
}
