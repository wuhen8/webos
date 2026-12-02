package ai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestChatStreamOpenAISSEEdgeCases(t *testing.T) {
	sse := strings.Join([]string{
		`data:{"choices":[{"delta":{"content":"a <"},"finish_reason":null}]}`,
		`data:{"choices":[{"delta":{"tool_calls":[{"index":2,"id":"call_2","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}]},"finish_reason":null}]}`,
		`data:{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_0","type":"function","function":{"name":"list_files","arguments":"{}"}}]},"finish_reason":null}]}`,
		`data:{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":120,"completion_tokens":35}}`,
		`data:[DONE]`,
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sse)
	}))
	defer srv.Close()

	var text strings.Builder
	var gotUsage *StreamUsage
	calls, err := chatStreamOpenAI(t.Context(), AIConfig{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		Model:   "test-model",
		RPM:     600,
	}, []ChatMessage{{Role: "user", Content: "hi"}}, nil, func(delta StreamDelta) {
		text.WriteString(delta.Content)
		if delta.Usage != nil {
			u := *delta.Usage
			gotUsage = &u
		}
	})
	if err != nil {
		t.Fatalf("chatStreamOpenAI failed: %v", err)
	}
	if text.String() != "a <" {
		t.Fatalf("content = %q, want %q", text.String(), "a <")
	}
	if len(calls) != 2 {
		t.Fatalf("len(calls) = %d, want 2: %#v", len(calls), calls)
	}
	if calls[0].ID != "call_0" || calls[1].ID != "call_2" {
		t.Fatalf("calls order = [%s, %s], want [call_0, call_2]", calls[0].ID, calls[1].ID)
	}
	if gotUsage == nil || gotUsage.InputTokens != 120 || gotUsage.OutputTokens != 35 {
		t.Fatalf("usage = %#v, want 120/35", gotUsage)
	}
}

func TestConvertMessagesForAnthropicPropagatesIsError(t *testing.T) {
	msgs := []ChatMessage{
		{Role: "user", Content: "run"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Type: "function", Function: FunctionCall{Name: "shell", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "c1", Content: "boom", IsError: true},
	}
	_, converted := convertMessagesForAnthropic(msgs)
	if len(converted) != 3 {
		t.Fatalf("len(converted) = %d, want 3", len(converted))
	}
	blocks, ok := converted[2].Content.([]anthropicContentBlock)
	if !ok || len(blocks) != 1 {
		t.Fatalf("unexpected tool result blocks: %#v", converted[2].Content)
	}
	if !blocks[0].IsError {
		t.Fatal("expected tool_result IsError=true")
	}
}

func TestConvertMessagesForResponsesPreservesImages(t *testing.T) {
	msgs := []ChatMessage{
		{
			Role: "user",
			Content: []ContentPart{
				{Type: "text", Text: "describe"},
				{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,AAAA"}},
			},
		},
	}
	_, input := convertMessagesForResponses(msgs)
	if len(input) != 1 {
		t.Fatalf("len(input) = %d, want 1", len(input))
	}
	parts, ok := input[0].Content.([]responsesContentPart)
	if !ok || len(parts) != 2 {
		t.Fatalf("unexpected responses user content: %#v", input[0].Content)
	}
	if parts[0].Type != "input_text" || parts[1].Type != "input_image" || parts[1].ImageURL != "data:image/png;base64,AAAA" {
		t.Fatalf("unexpected parts: %#v", parts)
	}
}

func TestGetHTTPClientCachesByProxyURL(t *testing.T) {
	c1, err := getHTTPClient("http://127.0.0.1:7890")
	if err != nil {
		t.Fatalf("getHTTPClient 1 failed: %v", err)
	}
	c2, err := getHTTPClient("http://127.0.0.1:7890")
	if err != nil {
		t.Fatalf("getHTTPClient 2 failed: %v", err)
	}
	if c1 != c2 {
		t.Fatal("expected proxy HTTP client to be cached and reused")
	}
}

func TestServiceEnsureSkillsIsIsolatedPerConversation(t *testing.T) {
	svc := NewService(nil)
	skillsDir := t.TempDir()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			convID := fmt.Sprintf("conv-%d", idx%3)
			sc := svc.ensureSkills(skillsDir, convID)
			if sc == nil {
				t.Errorf("nil SkillsContext for %s", convID)
			}
		}(i)
	}
	wg.Wait()

	scA := svc.ensureSkills(skillsDir, "conv-a")
	scB := svc.ensureSkills(skillsDir, "conv-b")
	if scA == scB {
		t.Fatal("expected separate SkillsContext instances per conversation")
	}
}

func TestToolRegistryExecuteUnknownToolReturnsError(t *testing.T) {
	reg := NewToolRegistry(nil, nil, nil)
	_, err := reg.Execute(t.Context(), "conv-1", "nonexistent_tool", []byte("{}"))
	if err == nil {
		t.Fatal("expected error for unknown tool")
	}
}
