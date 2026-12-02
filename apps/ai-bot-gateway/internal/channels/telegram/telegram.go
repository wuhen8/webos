package telegram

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
	"unicode/utf8"

	"ai-bot-gateway/internal/gateway"
	"ai-bot-gateway/internal/webos"
)

const (
	tgMaxMessageLen   = 4096
	tgStreamTextLimit = 4000
	tgStreamMinChars  = 80
	tgStreamInterval  = 2 * time.Second
)

type streamState struct {
	mu           sync.Mutex
	chatID       string
	messageID    int
	lastSentText string
	lastSentAt   time.Time
	blockedUntil time.Time
}

// Channel implements the Telegram Bot adapter using native Go HTTP long-polling.
type Channel struct {
	mu         sync.RWMutex
	host       *gateway.Manager
	token      string
	httpClient *http.Client
	lastUpdate int

	streamMu sync.Mutex
	streams  map[string]*streamState // convID -> streamState
}

func New() *Channel {
	return &Channel{
		streams: make(map[string]*streamState),
	}
}

func (c *Channel) ID() string          { return "telegram" }
func (c *Channel) DisplayName() string { return "Telegram" }
func (c *Channel) Description() string {
	return "通过 Telegram Bot API 长轮询收发消息，支持 MarkdownV2 流式编辑输出与图片/文件收发"
}

func (c *Channel) Fields() []gateway.ChannelFieldSchema {
	return []gateway.ChannelFieldSchema{
		{Key: "bot_token", Label: "Bot Token", Type: "password", Placeholder: "123456:ABC-DEF..."},
	}
}

func (c *Channel) ClientContext() webos.ClientContext {
	return webos.ClientContext{
		ID:           "bot-telegram",
		Platform:     "telegram",
		DisplayName:  "Telegram Bot",
		Capabilities: []string{"markdown_v2", "code_blocks", "bold", "italic", "links"},
		Constraints:  []string{"max_message_4096", "no_tables", "no_latex"},
		SystemHint:   "当前用户通过 Telegram 客户端对话。请避免使用复杂表格和 LaTeX 公式，代码块使用 ``` 包裹，回复尽量精炼。",
	}
}

func (c *Channel) Start(ctx context.Context, cfg gateway.ChannelConfig, host *gateway.Manager) error {
	token := strings.TrimSpace(cfg.Settings["bot_token"])
	if token == "" {
		host.SetChannelState(c.ID(), "error", "未配置 bot_token")
		return fmt.Errorf("未配置 bot_token")
	}

	client := host.HTTPClientForChannel(cfg, 40*time.Second)

	c.mu.Lock()
	c.host = host
	c.token = token
	c.httpClient = client
	c.mu.Unlock()

	if offsetStr := host.GetKV("tg_last_update_id"); offsetStr != "" {
		if v, err := strconv.Atoi(offsetStr); err == nil {
			c.lastUpdate = v
		}
	}

	// Verify token via getMe
	me, err := c.apiCall(ctx, "getMe", nil)
	if err != nil {
		host.SetChannelState(c.ID(), "error", err.Error())
		return err
	}
	var meResp struct {
		OK     bool `json:"ok"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
		Description string `json:"description"`
	}
	if json.Unmarshal(me, &meResp) != nil || !meResp.OK {
		msg := meResp.Description
		if msg == "" {
			msg = "getMe 鉴权失败"
		}
		host.SetChannelState(c.ID(), "error", msg)
		return fmt.Errorf("%s", msg)
	}

	host.SetChannelState(c.ID(), "running", "")
	host.LogChannel(c.ID(), "info", fmt.Sprintf("Telegram 已连接 (@%s)", meResp.Result.Username))

	failCount := 0
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		retryAfter, err := c.pollOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			host.LogChannel(c.ID(), "warn", "轮询异常: "+err.Error())
			delay := 3 * time.Second
			if retryAfter > 0 {
				delay = time.Duration(retryAfter) * time.Second
				failCount = 0
			} else {
				failCount++
				shift := failCount - 1
				if shift > 4 {
					shift = 4
				}
				delay = time.Duration(1<<shift) * time.Second
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			continue
		}
		failCount = 0
	}
}

type tgResponse struct {
	OK          bool        `json:"ok"`
	Description string      `json:"description"`
	ErrorCode   int         `json:"error_code"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
	Result []tgUpdate `json:"result"`
}

type tgUpdate struct {
	UpdateID int        `json:"update_id"`
	Message  *tgMessage `json:"message"`
}

type tgMessage struct {
	MessageID int `json:"message_id"`
	From      *struct {
		ID        int    `json:"id"`
		FirstName string `json:"first_name"`
	} `json:"from"`
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Text     string `json:"text"`
	Caption  string `json:"caption"`
	Photo    []struct {
		FileID       string `json:"file_id"`
		FileUniqueID string `json:"file_unique_id"`
	} `json:"photo"`
	Document *struct {
		FileID   string `json:"file_id"`
		FileName string `json:"file_name"`
	} `json:"document"`
}

func (c *Channel) pollOnce(ctx context.Context) (int, error) {
	offset := c.lastUpdate + 1
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?offset=%d&timeout=25&limit=10", c.token, offset)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, err
	}

	var parsed tgResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, fmt.Errorf("parse getUpdates: %w", err)
	}
	if !parsed.OK {
		return parsed.Parameters.RetryAfter, fmt.Errorf("%s", parsed.Description)
	}

	maxID := c.lastUpdate
	for _, upd := range parsed.Result {
		if upd.UpdateID > maxID {
			maxID = upd.UpdateID
		}
		if upd.Message != nil {
			c.handleMessage(ctx, upd.Message)
		}
	}
	if maxID > c.lastUpdate {
		c.lastUpdate = maxID
		c.host.SetKV("tg_last_update_id", strconv.Itoa(maxID))
	}
	return 0, nil
}

func (c *Channel) handleMessage(ctx context.Context, msg *tgMessage) {
	chatID := strconv.FormatInt(msg.Chat.ID, 10)
	allowed, newlyAuthorized := c.host.AuthorizeOrCheck(c.ID(), chatID)
	if newlyAuthorized {
		c.host.LogChannel(c.ID(), "info", fmt.Sprintf("自动授权首个用户: chat_id=%s", chatID))
		_ = c.SendText(ctx, chatID, fmt.Sprintf("✅ 你已被自动授权。\n\n你的 Chat ID: %s\n\n直接发消息即可开始对话。", chatID))
	}
	if !allowed {
		c.host.LogChannel(c.ID(), "warn", fmt.Sprintf("拒绝未授权用户: chat_id=%s", chatID))
		_ = c.SendText(ctx, chatID, fmt.Sprintf("🚫 未授权访问。\n\n你的 Chat ID: %s\n\n请联系管理员将此 ID 添加到网关白名单。", chatID))
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		text = strings.TrimSpace(msg.Caption)
	}
	if text == "/start" {
		_ = c.SendText(ctx, chatID, "你好！我是 WebOS AI 助手。直接发消息给我即可对话。")
		return
	}

	var attachments []gateway.InboundAttachment
	if len(msg.Photo) > 0 {
		best := msg.Photo[len(msg.Photo)-1]
		if data, err := c.downloadBotFile(ctx, best.FileID); err == nil {
			name := best.FileUniqueID
			if name == "" {
				name = best.FileID
			}
			attachments = append(attachments, gateway.InboundAttachment{FileName: name + ".jpg", Data: data})
		} else {
			c.host.LogChannel(c.ID(), "error", "下载图片失败: "+err.Error())
		}
	}
	if msg.Document != nil {
		if data, err := c.downloadBotFile(ctx, msg.Document.FileID); err == nil {
			name := msg.Document.FileName
			if name == "" {
				name = msg.Document.FileID
			}
			attachments = append(attachments, gateway.InboundAttachment{FileName: name, Data: data})
		} else {
			c.host.LogChannel(c.ID(), "error", "下载文档失败: "+err.Error())
		}
	}

	if text == "" && len(attachments) == 0 {
		return
	}

	_ = c.sendTyping(ctx, chatID)
	c.host.LogChannel(c.ID(), "info", fmt.Sprintf("[%s] 收到消息 (%d chars, %d files)", chatID, len([]rune(text)), len(attachments)))
	go func() {
		if err := c.host.SubmitMessage(context.Background(), c.ID(), chatID, text, attachments); err != nil {
			c.host.LogChannel(c.ID(), "error", "提交 AI 失败: "+err.Error())
			_ = c.SendText(context.Background(), chatID, "AI 处理失败: "+err.Error())
		}
	}()
}

func (c *Channel) downloadBotFile(ctx context.Context, fileID string) ([]byte, error) {
	raw, err := c.apiCall(ctx, "getFile", map[string]string{"file_id": fileID})
	if err != nil {
		return nil, err
	}
	var resp struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || !resp.OK || resp.Result.FilePath == "" {
		return nil, fmt.Errorf("getFile failed")
	}

	dlURL := fmt.Sprintf("https://api.telegram.org/file/bot%s/%s", c.token, resp.Result.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, err
	}
	httpResp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", httpResp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(httpResp.Body, 50<<20))
}

func (c *Channel) sendTyping(ctx context.Context, chatID string) error {
	_, err := c.apiCall(ctx, "sendChatAction", map[string]string{
		"chat_id": chatID,
		"action":  "typing",
	})
	return err
}

func (c *Channel) OnStreamDelta(ctx context.Context, routeKey, convID, delta, fullText string) {
	c.streamMu.Lock()
	st, ok := c.streams[convID]
	if !ok {
		st = &streamState{chatID: routeKey}
		c.streams[convID] = st
	}
	c.streamMu.Unlock()

	st.mu.Lock()
	defer st.mu.Unlock()

	now := time.Now()
	if !st.blockedUntil.IsZero() && now.Before(st.blockedUntil) {
		return
	}
	grown := len(fullText) - len(st.lastSentText)
	if st.messageID > 0 && grown < tgStreamMinChars && time.Since(st.lastSentAt) < tgStreamInterval {
		return
	}
	if st.messageID == 0 && len(fullText) < 16 && time.Since(st.lastSentAt) < tgStreamInterval {
		return
	}

	snippet := fullText
	if len(snippet) > tgStreamTextLimit {
		snippet = snippet[:tgStreamTextLimit]
	}
	if snippet == st.lastSentText || strings.TrimSpace(snippet) == "" {
		return
	}

	if st.messageID == 0 {
		msgID, err := c.sendSingleText(ctx, routeKey, snippet)
		st.lastSentAt = now
		if err == nil && msgID > 0 {
			st.messageID = msgID
			st.lastSentText = snippet
		}
	} else {
		retryAfter, err := c.editMessageText(ctx, routeKey, st.messageID, snippet)
		st.lastSentAt = now
		if err == nil {
			st.lastSentText = snippet
		} else if retryAfter > 0 {
			st.blockedUntil = now.Add(time.Duration(retryAfter) * time.Second)
		}
	}
}

func (c *Channel) OnStreamDone(ctx context.Context, routeKey, convID, fullText string) {
	c.streamMu.Lock()
	st := c.streams[convID]
	delete(c.streams, convID)
	c.streamMu.Unlock()

	if st == nil || st.messageID == 0 {
		_ = c.SendText(ctx, routeKey, fullText)
		return
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	chunks := splitTelegramText(fullText, tgMaxMessageLen)
	if len(chunks) == 0 {
		return
	}

	// Update the existing streamed message with the first chunk, then send any overflow chunks.
	if chunks[0] != st.lastSentText {
		if _, err := c.editMessageText(ctx, routeKey, st.messageID, chunks[0]); err != nil && len(chunks) == 1 {
			_ = c.SendText(ctx, routeKey, chunks[0])
			return
		}
	}
	for _, chunk := range chunks[1:] {
		_, _ = c.sendSingleText(ctx, routeKey, chunk)
	}
}

func (c *Channel) OnStreamError(ctx context.Context, routeKey, convID, errMsg string) {
	c.streamMu.Lock()
	delete(c.streams, convID)
	c.streamMu.Unlock()
	if errMsg != "" {
		_ = c.SendText(ctx, routeKey, "AI 错误: "+errMsg)
	}
}

func (c *Channel) SendText(ctx context.Context, routeKey string, text string) error {
	chunks := splitTelegramText(text, tgMaxMessageLen)
	for _, chunk := range chunks {
		if _, err := c.sendSingleText(ctx, routeKey, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (c *Channel) sendSingleText(ctx context.Context, chatID, text string) (int, error) {
	payload := map[string]interface{}{
		"chat_id": chatID,
		"text":    text,
	}
	if escaped, ok := escapeMarkdownV2(text); ok {
		payload["text"] = escaped
		payload["parse_mode"] = "MarkdownV2"
	}

	raw, err := c.apiCall(ctx, "sendMessage", payload)
	if err != nil {
		return 0, err
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &resp) == nil && !resp.OK {
		// Retry plain text if MarkdownV2 failed
		if _, hasPM := payload["parse_mode"]; hasPM {
			delete(payload, "parse_mode")
			payload["text"] = text
			raw, err = c.apiCall(ctx, "sendMessage", payload)
			if err != nil {
				return 0, err
			}
			_ = json.Unmarshal(raw, &resp)
		}
	}
	if !resp.OK {
		return 0, fmt.Errorf("telegram sendMessage: %s", resp.Description)
	}
	return resp.Result.MessageID, nil
}

func (c *Channel) editMessageText(ctx context.Context, chatID string, messageID int, text string) (int, error) {
	payload := map[string]interface{}{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       text,
	}
	if escaped, ok := escapeMarkdownV2(text); ok {
		payload["text"] = escaped
		payload["parse_mode"] = "MarkdownV2"
	}

	raw, err := c.apiCall(ctx, "editMessageText", payload)
	if err != nil {
		return 0, err
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		ErrorCode   int    `json:"error_code"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	_ = json.Unmarshal(raw, &resp)
	if !resp.OK {
		if strings.Contains(strings.ToLower(resp.Description), "message is not modified") {
			return 0, nil
		}
		if resp.Parameters.RetryAfter > 0 {
			return resp.Parameters.RetryAfter, fmt.Errorf("rate limited")
		}
		// Retry plain text fallback
		if _, hasPM := payload["parse_mode"]; hasPM {
			delete(payload, "parse_mode")
			payload["text"] = text
			raw, err = c.apiCall(ctx, "editMessageText", payload)
			if err == nil {
				_ = json.Unmarshal(raw, &resp)
				if resp.OK || strings.Contains(strings.ToLower(resp.Description), "message is not modified") {
					return 0, nil
				}
			}
		}
		return 0, fmt.Errorf("editMessageText: %s", resp.Description)
	}
	return 0, nil
}

func (c *Channel) SendMedia(ctx context.Context, routeKey string, media gateway.OutboundMedia) error {
	apiMethod := "sendDocument"
	fileField := "document"
	if strings.HasPrefix(media.MimeType, "image/") {
		apiMethod = "sendPhoto"
		fileField = "photo"
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("chat_id", routeKey)
	if media.Caption != "" {
		_ = writer.WriteField("caption", media.Caption)
	}
	part, err := writer.CreateFormFile(fileField, media.FileName)
	if err != nil {
		return err
	}
	if _, err := part.Write(media.Data); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}

	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/%s", c.token, apiMethod)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed tgResponse
	if json.Unmarshal(raw, &parsed) == nil && !parsed.OK {
		return fmt.Errorf("%s failed: %s", apiMethod, parsed.Description)
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s HTTP %d", apiMethod, resp.StatusCode)
	}
	return nil
}

func (c *Channel) apiCall(ctx context.Context, method string, payload interface{}) ([]byte, error) {
	c.mu.RLock()
	token := c.token
	client := c.httpClient
	c.mu.RUnlock()
	if token == "" || client == nil {
		return nil, fmt.Errorf("telegram client not initialized")
	}

	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/%s", token, method)
	httpMethod := http.MethodGet
	if payload != nil {
		httpMethod = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, httpMethod, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func splitTelegramText(text string, limit int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	for len(text) > limit {
		cut := limit
		prefix := text[:cut]
		if idx := strings.LastIndex(prefix, "\n\n"); idx >= limit/2 {
			cut = idx + 2
		} else if idx := strings.LastIndex(prefix, "\n"); idx >= limit/2 {
			cut = idx + 1
		} else if idx := strings.LastIndexAny(prefix, "。！？；：.!?;:"); idx >= limit/2 {
			_, size := utf8.DecodeRuneInString(prefix[idx:])
			if size > 0 {
				cut = idx + size
			} else {
				cut = idx + 1
			}
		} else if idx := strings.LastIndexAny(prefix, " \t"); idx >= limit/2 {
			cut = idx + 1
		}
		out = append(out, text[:cut])
		text = strings.TrimLeft(text[cut:], "\n")
	}
	if text != "" {
		out = append(out, text)
	}
	return out
}

func escapeMarkdownV2(text string) (string, bool) {
	var result strings.Builder
	lines := strings.SplitAfter(text, "\n")
	inCB := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inCB {
			if trimmed == "```" {
				inCB = false
			}
			result.WriteString(line)
			continue
		}
		if strings.HasPrefix(trimmed, "```") {
			inCB = true
			result.WriteString(line)
			continue
		}
		result.WriteString(escapeLine(line))
	}
	if inCB {
		return "", false
	}
	return result.String(), true
}

func escapeLine(line string) string {
	var b strings.Builder
	inInlineCode := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '`' {
			inInlineCode = !inInlineCode
			b.WriteByte(ch)
			continue
		}
		if inInlineCode {
			b.WriteByte(ch)
			continue
		}
		switch ch {
		case '_', '*', '[', ']', '(', ')', '~', '>', '#', '+', '-', '=', '|', '{', '}', '.', '!':
			b.WriteByte('\\')
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}
