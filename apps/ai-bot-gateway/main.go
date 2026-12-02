package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ai-bot-gateway/internal/channels/feishu"
	"ai-bot-gateway/internal/channels/qq"
	"ai-bot-gateway/internal/channels/telegram"
	"ai-bot-gateway/internal/channels/weixin"
	"ai-bot-gateway/internal/gateway"
	"ai-bot-gateway/internal/webos"
)

func main() {
	dataDir := os.Getenv("WEBOS_DATA_DIR")
	if dataDir == "" {
		home, _ := os.UserHomeDir()
		dataDir = filepath.Join(home, ".webos", "ai-bot-gateway")
	}

	baseURL := os.Getenv("WEBOS_URL")
	wsURL := os.Getenv("WEBOS_WS_URL")
	apiToken := os.Getenv("WEBOS_API_TOKEN")
	appPort := os.Getenv("WEBOS_APP_PORT")
	if appPort == "" {
		appPort = "18790"
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client := webos.NewClient(baseURL, wsURL, apiToken)
	mgr := gateway.NewManager(dataDir, client)

	mgr.Register(telegram.New())
	mgr.Register(feishu.New())
	mgr.Register(qq.New())
	mgr.Register(weixin.New())

	go client.Run(ctx)
	mgr.StartAll(ctx)

	srv := &http.Server{
		Addr:    "127.0.0.1:" + appPort,
		Handler: gateway.NewHTTPHandler(mgr, client),
	}

	go func() {
		log.Printf("[Gateway] control HTTP API listening on http://127.0.0.1:%s", appPort)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[Gateway] HTTP server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("[Gateway] shutting down...")

	mgr.StopAll()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	fmt.Println("[Gateway] stopped")
}
