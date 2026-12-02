package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"unicode"

	"webos-backend/internal/database"
)

const (
	defaultMaxInputTokens = 128000
	defaultRecentMessages = 5
	summaryMaxWords       = 500
	toolResultTruncate    = 500
)

// EstimateTokens estimates the token count of a string.
// ASCII characters count as ~0.25 tokens each, CJK characters as ~1.5 tokens each.
func EstimateTokens(s string) int {
	tokens := 0
	for _, r := range s {
		if r <= 127 {
			// ASCII: roughly 4 chars per token
			tokens += 1 // we'll divide at the end
		} else if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hiragana, r) {
			tokens += 6 // CJK: ~1.5 tokens, scaled by 4
		} else {
			tokens += 3 // other unicode: ~0.75 tokens, scaled by 4
		}
	}
	return tokens / 4
}

// truncateUTF8 truncates s to at most maxRunes Unicode code points, appending "..." if truncated.
func truncateUTF8(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

// EstimateToolsTokens estimates the token count of tool definitions sent to the model.
func EstimateToolsTokens(tools []ToolDef) int {
	if len(tools) == 0 {
		return 0
	}
	b, err := json.Marshal(tools)
	if err != nil {
		return len(tools) * 150
	}
	return EstimateTokens(string(b))
}

// EstimateMessageTokens estimates the token count of a single ChatMessage.
func EstimateMessageTokens(msg ChatMessage) int {
	tokens := 4 // message overhead (role, separators)

	// Content
	switch v := msg.Content.(type) {
	case string:
		tokens += EstimateTokens(v)
	case []ContentPart:
		for _, p := range v {
			if p.Text != "" {
				tokens += EstimateTokens(p.Text)
			}
			if p.ImageURL != nil {
				tokens += 85 // rough estimate for image token overhead
			}
		}
	}

	// Tool calls
	for _, tc := range msg.ToolCalls {
		tokens += EstimateTokens(tc.Function.Name) + EstimateTokens(tc.Function.Arguments) + 10
	}

	// Tool call ID
	if msg.ToolCallID != "" {
		tokens += 10
	}

	return tokens
}

// GenerateSummary uses the LLM to generate a summary of the given messages.
func GenerateSummary(ctx context.Context, cfg AIConfig, messages []ChatMessage) (string, error) {
	// Format messages into text for summarization
	var sb strings.Builder
	for _, msg := range messages {
		role := msg.Role
		switch v := msg.Content.(type) {
		case string:
			content := v
			if role == "tool" && len(content) > toolResultTruncate {
				content = content[:toolResultTruncate] + "...(截断)"
			}
			if content != "" {
				fmt.Fprintf(&sb, "[%s]: %s\n", role, content)
			}
		}
		if len(msg.ToolCalls) > 0 {
			for _, tc := range msg.ToolCalls {
				args := tc.Function.Arguments
				if len(args) > toolResultTruncate {
					args = args[:toolResultTruncate] + "..."
				}
				fmt.Fprintf(&sb, "[%s 调用工具 %s]: %s\n", role, tc.Function.Name, args)
			}
		}
	}

	summaryMessages := []ChatMessage{
		{
			Role:    "system",
			Content: fmt.Sprintf("你是一个对话摘要助手。请将以下对话内容压缩为不超过%d字的中文摘要。保留关键信息：用户的主要需求、重要的操作结果、关键决策和结论。不要遗漏重要的文件路径、命令或错误信息。", summaryMaxWords),
		},
		{
			Role:    "user",
			Content: "请总结以下对话：\n\n" + sb.String(),
		},
	}

	var result strings.Builder
	_, err := ChatStream(ctx, cfg, summaryMessages, nil, func(delta StreamDelta) {
		if delta.Content != "" {
			result.WriteString(delta.Content)
		}
	})
	if err != nil {
		return "", fmt.Errorf("生成摘要失败: %w", err)
	}

	return result.String(), nil
}

// findSafeSplitPoint finds a split index in messages such that:
// - at least recentN messages are kept after the split
// - tool_call/tool_result pairs are not broken apart
// Returns the index where "recent" messages start (messages[splitPoint:] are kept intact).
func findSafeSplitPoint(messages []ChatMessage, recentN int) int {
	if len(messages) <= recentN {
		return 0
	}

	splitPoint := len(messages) - recentN

	// Walk backward from splitPoint to ensure we don't split a tool_call/tool pair.
	// If messages[splitPoint] is a "tool" message, we need to include the preceding
	// assistant message with tool_calls too.
	for splitPoint > 0 && messages[splitPoint].Role == "tool" {
		splitPoint--
	}

	return splitPoint
}

// BuildContext constructs the message array for the LLM.
// If a summary exists (from /compress), messages covered by the summary are replaced with it.
// If tokens still exceed the context window, simple truncation is applied.
func BuildContext(ctx context.Context, cfg AIConfig, convID, systemPrompt string, history []ChatMessage, historyRows []database.AIMessageRow) ([]ChatMessage, bool, error) {
	contextWindow := cfg.MaxInputTokens
	if contextWindow <= 0 {
		contextWindow = defaultMaxInputTokens
	}
	recentN := cfg.RecentMessages
	if recentN <= 0 {
		recentN = defaultRecentMessages
	}

	systemMsg := ChatMessage{Role: "system", Content: systemPrompt}
	compressed := false
	threshold := int(float64(contextWindow) * 0.85)

	// Step 1: If a summary exists, replace early messages with it
	var summaryPrefix []ChatMessage
	effectiveHistory := history
	existingSummary, err := database.GetLatestSummary(convID)
	if err != nil {
		log.Printf("[ai] 查询摘要失败: %v", err)
	}
	if existingSummary != nil && len(historyRows) > 0 {
		// Find the index in history where messages after the summary start
		summaryEndIdx := 0
		for i, row := range historyRows {
			if row.ID > existingSummary.UpToMsgID {
				summaryEndIdx = i
				break
			}
			// If all rows are covered by summary, point past the end
			if i == len(historyRows)-1 {
				summaryEndIdx = len(historyRows)
			}
		}
		if summaryEndIdx > 0 {
			summaryPrefix = []ChatMessage{
				{
					Role:    "user",
					Content: "以下是之前对话的摘要：\n\n" + existingSummary.Content,
				},
				{
					Role:    "assistant",
					Content: "好的，我已了解之前的对话内容。请继续。",
				},
			}
			effectiveHistory = history[summaryEndIdx:]
			compressed = true
			log.Printf("[ai] 使用摘要替换前 %d 条消息, 保留 %d 条后续消息", summaryEndIdx, len(effectiveHistory))
		}
	}

	sanitizedHistory := sanitizeMessages(effectiveHistory)

	// Step 2: Check if within budget (including system prompt and pinned summary prefix)
	totalTokens := EstimateMessageTokens(systemMsg)
	for _, m := range summaryPrefix {
		totalTokens += EstimateMessageTokens(m)
	}
	for _, msg := range sanitizedHistory {
		totalTokens += EstimateMessageTokens(msg)
	}
	if totalTokens <= threshold {
		result := make([]ChatMessage, 0, 1+len(summaryPrefix)+len(sanitizedHistory))
		result = append(result, systemMsg)
		result = append(result, summaryPrefix...)
		result = append(result, sanitizedHistory...)
		return result, compressed, nil
	}

	// Step 3: Over budget — truncate only non-summary history while keeping summaryPrefix pinned
	log.Printf("[ai] 对话 %s token 估算 %d 超过阈值 %d，执行截断", convID, totalTokens, threshold)
	splitPoint := findSafeSplitPoint(sanitizedHistory, recentN)
	recentMessages := sanitizedHistory
	if splitPoint > 0 {
		recentMessages = sanitizedHistory[splitPoint:]
		log.Printf("[ai] 截断: 丢弃 %d 条早期消息, 保留 %d 条最近消息", splitPoint, len(recentMessages))
	}

	result := make([]ChatMessage, 0, 1+len(summaryPrefix)+len(recentMessages))
	result = append(result, systemMsg)
	result = append(result, summaryPrefix...)
	result = append(result, sanitizeMessages(recentMessages)...)
	return result, true, nil
}

func hasNonEmptyContent(content interface{}) bool {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v) != ""
	case []ContentPart:
		return len(v) > 0
	default:
		return content != nil
	}
}

// sanitizeMessages ensures tool_call/tool_result pairs are complete and properly ordered.
// - Removes orphaned tool messages with no preceding matching assistant tool_call.
// - Strips tool_calls from assistant messages if their contiguous tool responses are missing.
// This prevents 400 errors from providers that strictly validate message sequences.
func sanitizeMessages(messages []ChatMessage) []ChatMessage {
	result := make([]ChatMessage, 0, len(messages))
	for i := 0; i < len(messages); i++ {
		msg := messages[i]
		if msg.Role == "tool" {
			log.Printf("[ai] sanitize: 移除孤立的 tool 消息 (tool_call_id=%s)", msg.ToolCallID)
			continue
		}

		if msg.Role == "assistant" && len(msg.ToolCalls) > 0 {
			// Scan contiguous tool messages immediately following this assistant message
			respondedIDs := make(map[string]bool)
			j := i + 1
			for j < len(messages) && messages[j].Role == "tool" {
				if messages[j].ToolCallID != "" {
					respondedIDs[messages[j].ToolCallID] = true
				}
				j++
			}

			keptCalls := make([]ToolCall, 0, len(msg.ToolCalls))
			keptIDs := make(map[string]bool, len(msg.ToolCalls))
			for _, tc := range msg.ToolCalls {
				if tc.ID != "" && respondedIDs[tc.ID] {
					keptCalls = append(keptCalls, tc)
					keptIDs[tc.ID] = true
				} else {
					log.Printf("[ai] sanitize: 移除未收到响应的 tool_call (id=%s, name=%s)", tc.ID, tc.Function.Name)
				}
			}

			if len(keptCalls) > 0 {
				cp := msg
				cp.ToolCalls = keptCalls
				result = append(result, cp)
				emittedToolIDs := make(map[string]bool, len(keptCalls))
				for k := i + 1; k < j; k++ {
					tmsg := messages[k]
					if keptIDs[tmsg.ToolCallID] && !emittedToolIDs[tmsg.ToolCallID] {
						result = append(result, tmsg)
						emittedToolIDs[tmsg.ToolCallID] = true
					} else {
						log.Printf("[ai] sanitize: 移除无效或重复的 tool 消息 (tool_call_id=%s)", tmsg.ToolCallID)
					}
				}
			} else if hasNonEmptyContent(msg.Content) {
				cp := msg
				cp.ToolCalls = nil
				result = append(result, cp)
			}

			i = j - 1
			continue
		}

		result = append(result, msg)
	}
	return result
}

// rowsToMessages converts database rows to ChatMessages (same logic as HistoryManager.LoadMessages).
func rowsToMessages(rows []database.AIMessageRow) []ChatMessage {
	var msgs []ChatMessage
	for _, r := range rows {
		content := r.Content
		isErr := false
		// Strip leaked <think>/</think> tags from content to prevent context pollution
		if r.Role == "assistant" {
			content = stripThinkTags(content)
		} else if r.Role == "tool" {
			content, isErr = decodeStoredToolMessage(content)
		}
		msg := ChatMessage{
			Role:    r.Role,
			Content: content,
			IsError: isErr,
		}
		if r.ToolCalls.Valid && r.ToolCalls.String != "" {
			var calls []ToolCall
			if err := json.Unmarshal([]byte(r.ToolCalls.String), &calls); err == nil {
				msg.ToolCalls = calls
			}
		}
		if r.ToolCallID.Valid {
			msg.ToolCallID = r.ToolCallID.String
		}
		msgs = append(msgs, msg)
	}
	return msgs
}

// stripThinkTags removes <think>...</think> blocks and stray tags from content.
func stripThinkTags(s string) string {
	for {
		start := strings.Index(s, "<think>")
		if start == -1 {
			break
		}
		end := strings.Index(s[start:], "</think>")
		if end == -1 {
			// Unclosed <think> — remove from tag to end
			s = s[:start]
		} else {
			s = s[:start] + s[start+end+len("</think>"):]
		}
	}
	s = strings.ReplaceAll(s, "</think>", "")
	return strings.TrimSpace(s)
}
