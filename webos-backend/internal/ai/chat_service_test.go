package ai

import (
	"context"
	"testing"

	"webos-backend/internal/database"
)

func TestChatServiceStopConversationClearsPendingAndCancelsMatchingRun(t *testing.T) {
	setupAIChatTestDB(t)

	if err := database.CreateConversation("conv-stop", "Stop", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation failed: %v", err)
	}
	if _, err := database.EnqueueAIMessage("conv-stop", "queued-1", "client-1", "provider-1", "model-1"); err != nil {
		t.Fatalf("EnqueueAIMessage 1 failed: %v", err)
	}
	if _, err := database.EnqueueAIMessage("conv-stop", "queued-2", "client-1", "provider-1", "model-1"); err != nil {
		t.Fatalf("EnqueueAIMessage 2 failed: %v", err)
	}

	svc := NewService(nil)
	executor := NewAIExecutor(svc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	executor.conversations["conv-stop"] = &conversationState{running: true, streaming: true, cancelFn: cancel}
	chatSvc := NewChatService(executor, svc)

	result, err := chatSvc.StopConversation("conv-stop")
	if err != nil {
		t.Fatalf("StopConversation failed: %v", err)
	}
	if !result.StoppedActive {
		t.Fatal("StoppedActive = false, want true")
	}
	if result.ClearedPending != 2 {
		t.Fatalf("ClearedPending = %d, want 2", result.ClearedPending)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("expected running context to be cancelled")
	}
	if got := database.PendingAIQueueCount(); got != 0 {
		t.Fatalf("PendingAIQueueCount = %d, want 0", got)
	}
}

func TestChatServiceStopConversationDoesNotCancelOtherConversation(t *testing.T) {
	setupAIChatTestDB(t)

	if err := database.CreateConversation("conv-running", "Running", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation conv-running failed: %v", err)
	}
	if err := database.CreateConversation("conv-target", "Target", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation conv-target failed: %v", err)
	}
	if _, err := database.EnqueueAIMessage("conv-target", "queued-1", "client-1", "provider-1", "model-1"); err != nil {
		t.Fatalf("EnqueueAIMessage failed: %v", err)
	}

	svc := NewService(nil)
	executor := NewAIExecutor(svc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	executor.conversations["conv-running"] = &conversationState{running: true, streaming: true, cancelFn: cancel}
	chatSvc := NewChatService(executor, svc)

	result, err := chatSvc.StopConversation("conv-target")
	if err != nil {
		t.Fatalf("StopConversation failed: %v", err)
	}
	if result.StoppedActive {
		t.Fatal("StoppedActive = true, want false")
	}
	if result.ClearedPending != 1 {
		t.Fatalf("ClearedPending = %d, want 1", result.ClearedPending)
	}
	select {
	case <-ctx.Done():
		t.Fatal("unexpected cancellation for running conversation")
	default:
	}
	if !executor.IsConversationRunning("conv-running") {
		t.Fatal("conv-running should still be running")
	}
}

func TestChatServiceDeleteConversationStopsActiveRunAndClearsPending(t *testing.T) {
	setupAIChatTestDB(t)

	if err := database.CreateConversation("conv-delete", "Delete", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation failed: %v", err)
	}
	if err := database.InsertMessage("conv-delete", "user", "hello", nil, nil, ""); err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}
	if _, err := database.EnqueueAIMessage("conv-delete", "queued-1", "client-1", "provider-1", "model-1"); err != nil {
		t.Fatalf("EnqueueAIMessage failed: %v", err)
	}

	svc := NewService(nil)
	executor := NewAIExecutor(svc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	executor.conversations["conv-delete"] = &conversationState{running: true, streaming: true, cancelFn: cancel}
	svc.Executor = executor
	chatSvc := NewChatService(executor, svc)

	if err := chatSvc.DeleteConversation("conv-delete"); err != nil {
		t.Fatalf("DeleteConversation failed: %v", err)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("expected running context to be cancelled")
	}
	if got := database.PendingAIQueueCount(); got != 0 {
		t.Fatalf("PendingAIQueueCount = %d, want 0", got)
	}
	conv, err := database.GetConversation("conv-delete")
	if err != nil {
		t.Fatalf("GetConversation failed: %v", err)
	}
	if conv != nil {
		t.Fatal("conversation still exists after delete")
	}
	rows, err := database.ListMessages("conv-delete")
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("ListMessages len = %d, want 0", len(rows))
	}
}

func TestChatServiceIsChatActiveUsesExecutorAndPendingQueue(t *testing.T) {
	setupAIChatTestDB(t)

	if err := database.CreateConversation("conv-running", "Running", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation conv-running failed: %v", err)
	}
	if err := database.CreateConversation("conv-pending", "Pending", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation conv-pending failed: %v", err)
	}
	if err := database.CreateConversation("conv-idle", "Idle", "provider-1", "model-1"); err != nil {
		t.Fatalf("CreateConversation conv-idle failed: %v", err)
	}
	if _, err := database.EnqueueAIMessage("conv-pending", "queued-1", "client-1", "provider-1", "model-1"); err != nil {
		t.Fatalf("EnqueueAIMessage failed: %v", err)
	}

	svc := NewService(nil)
	executor := NewAIExecutor(svc)
	executor.conversations["conv-running"] = &conversationState{running: true, streaming: true}
	chatSvc := NewChatService(executor, svc)

	if !chatSvc.IsChatActive("conv-running") {
		t.Fatal("conv-running should be active")
	}
	if !chatSvc.IsChatActive("conv-pending") {
		t.Fatal("conv-pending should be active because queue has pending work")
	}
	if chatSvc.IsChatActive("conv-idle") {
		t.Fatal("conv-idle should be inactive")
	}
}

func TestChatServiceSlashCommandOnEmptyConvDoesNotCreateConversation(t *testing.T) {
	setupAIChatTestDB(t)

	svc := NewService(nil)
	executor := NewAIExecutor(svc)
	chatSvc := NewChatService(executor, svc)

	res := chatSvc.SendMessage("", "/help", "client-1", "", "")
	if !res.Accepted {
		t.Fatalf("expected Accepted=true, got %+v", res)
	}
	if res.ConversationID != "" {
		t.Fatalf("expected empty ConversationID for slash command, got %q", res.ConversationID)
	}
	convs, err := database.ListConversations()
	if err != nil {
		t.Fatalf("ListConversations failed: %v", err)
	}
	if len(convs) != 0 {
		t.Fatalf("expected 0 conversations created for /help, got %d", len(convs))
	}
}

func TestChatServiceStaleConversationIDAutoRecreatesConversation(t *testing.T) {
	setupAIChatTestDB(t)
	if err := database.SetPreference("ai_config", `{"providers":[{"id":"provider-1","name":"Provider 1","baseUrl":"https://example.com","apiKey":"test-key","models":["model-1"]}]}`); err != nil {
		t.Fatalf("SetPreference failed: %v", err)
	}

	svc := NewService(nil)
	executor := NewAIExecutor(svc)
	chatSvc := NewChatService(executor, svc)

	res := chatSvc.SendMessage("deleted-conv-id", "你好", "weixin-ai-bot", "", "")
	if !res.Accepted {
		t.Fatalf("expected Accepted=true, got %+v", res)
	}
	if res.ConversationID == "" || res.ConversationID == "deleted-conv-id" {
		t.Fatalf("expected new conversation ID, got %q", res.ConversationID)
	}
	conv, err := database.GetConversation(res.ConversationID)
	if err != nil || conv == nil {
		t.Fatalf("expected new conversation %q in DB, err=%v", res.ConversationID, err)
	}

	cmdRes := chatSvc.SendMessage("deleted-conv-id", "/help", "weixin-ai-bot", "", "")
	if !cmdRes.Accepted {
		t.Fatalf("expected Accepted=true for slash command, got %+v", cmdRes)
	}
	if cmdRes.ConversationID != "" {
		t.Fatalf("expected cleared stale ConversationID for slash command, got %q", cmdRes.ConversationID)
	}
}
