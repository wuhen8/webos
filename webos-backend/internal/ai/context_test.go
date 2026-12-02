package ai

import (
	"strings"
	"testing"
	"unicode/utf8"

	"webos-backend/internal/database"
)

func TestSanitizeMessagesRemovesDanglingToolCallsAndOrphanedTools(t *testing.T) {
	msgs := []ChatMessage{
		{Role: "tool", Content: "leading orphan", ToolCallID: "call-0"},
		{Role: "user", Content: "hi"},
		{
			Role:    "assistant",
			Content: "let me check",
			ToolCalls: []ToolCall{
				{ID: "call-1", Type: "function", Function: FunctionCall{Name: "read_file", Arguments: "{}"}},
				{ID: "call-2", Type: "function", Function: FunctionCall{Name: "list_files", Arguments: "{}"}},
			},
		},
		{Role: "tool", Content: "ok-1", ToolCallID: "call-1"},
		{Role: "user", Content: "next"},
		{Role: "tool", Content: "late orphan", ToolCallID: "call-2"},
		{
			Role: "assistant",
			ToolCalls: []ToolCall{
				{ID: "call-3", Type: "function", Function: FunctionCall{Name: "shell", Arguments: "{}"}},
			},
		},
		{Role: "user", Content: "after crash"},
	}

	got := sanitizeMessages(msgs)
	if len(got) != 5 {
		t.Fatalf("len(got) = %d, want 5: %#v", len(got), got)
	}
	if got[0].Role != "user" || got[0].Content != "hi" {
		t.Fatalf("got[0] = %#v", got[0])
	}
	if got[1].Role != "assistant" || len(got[1].ToolCalls) != 1 || got[1].ToolCalls[0].ID != "call-1" {
		t.Fatalf("got[1] = %#v, want only call-1 kept", got[1])
	}
	if got[2].Role != "tool" || got[2].ToolCallID != "call-1" {
		t.Fatalf("got[2] = %#v", got[2])
	}
	if got[3].Role != "user" || got[3].Content != "next" {
		t.Fatalf("got[3] = %#v", got[3])
	}
	if got[4].Role != "user" || got[4].Content != "after crash" {
		t.Fatalf("got[4] = %#v", got[4])
	}
}

func TestBuildContextKeepsSummaryPinnedWhenTruncating(t *testing.T) {
	setupAIChatTestDB(t)

	const convID = "conv-summary-pin"
	mustCreateConversation(t, convID, "Summary Pin")

	for i := 0; i < 8; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		content := strings.Repeat("长文本消息内容测试 ", 60)
		if err := database.InsertMessage(convID, role, content, nil, nil, ""); err != nil {
			t.Fatalf("InsertMessage %d failed: %v", i, err)
		}
	}

	rows, err := database.ListMessages(convID)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	if err := database.InsertSummary(convID, "这是核心摘要内容", rows[1].ID); err != nil {
		t.Fatalf("InsertSummary failed: %v", err)
	}

	cfg := AIConfig{
		MaxInputTokens: 500, // Force step 3 truncation after summary
		RecentMessages: 2,
	}
	history := rowsToMessages(rows)
	built, compressed, err := BuildContext(t.Context(), cfg, convID, "system", history, rows)
	if err != nil {
		t.Fatalf("BuildContext failed: %v", err)
	}
	if !compressed {
		t.Fatal("expected compressed=true")
	}
	// Expected: [system, summary_user, summary_ack, recent_1, recent_2]
	if len(built) != 5 {
		t.Fatalf("len(built) = %d, want 5", len(built))
	}
	if s, ok := built[1].Content.(string); !ok || !strings.Contains(s, "这是核心摘要内容") {
		t.Fatalf("built[1] lost summary: %#v", built[1])
	}
	if built[2].Role != "assistant" {
		t.Fatalf("built[2] = %#v, want assistant ack", built[2])
	}
}

func TestTruncateUTF8PreservesValidEncoding(t *testing.T) {
	s := "你好世界这是一个测试字符串"
	got := truncateUTF8(s, 5)
	if !utf8.ValidString(got) {
		t.Fatalf("invalid UTF-8: %q", got)
	}
	if got != "你好世界这..." {
		t.Fatalf("got = %q, want %q", got, "你好世界这...")
	}
}
