package weixin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ai-bot-gateway/internal/gateway"
	"ai-bot-gateway/internal/webos"
)

func TestWeixinQRLoginGeneratesLocalPNGAndAutoStartsChannel(t *testing.T) {
	var statusCalls atomic.Int32
	var pollCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"qrcode":             "qr-token-123",
				"qrcode_img_content": "https://liteapp.weixin.qq.com/q/test?qrcode=qr-token-123",
			})
		case "/ilink/bot/get_qrcode_status":
			n := statusCalls.Add(1)
			switch n {
			case 1:
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "wait"})
			case 2:
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "scaned"})
			default:
				_ = json.NewEncoder(w).Encode(map[string]string{
					"status":        "confirmed",
					"bot_token":     "wx-bot-tok-xyz",
					"ilink_user_id": "wx-user-001",
				})
			}
		case "/ilink/bot/getupdates":
			pollCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ret":          0,
				"get_updates_buf": "buf1",
				"msgs":         []interface{}{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := webos.NewClient("http://127.0.0.1:8080", "ws://127.0.0.1:8080/api/ws", "tok")
	mgr := gateway.NewManager(t.TempDir(), client)
	ch := New()
	mgr.Register(ch)
	defer mgr.StopAll()

	if err := mgr.UpdateChannelConfig("weixin", gateway.ChannelConfig{
		ID:        "weixin",
		Enabled:   false,
		ProxyMode: gateway.ProxyModeDirect,
		Settings: map[string]string{
			"base_url":       srv.URL,
			"login_base_url": srv.URL,
			"bot_type":       "3",
		},
	}); err != nil {
		t.Fatalf("UpdateChannelConfig: %v", err)
	}

	res, err := mgr.HandleChannelAction(context.Background(), "weixin", "qr_start", nil)
	if err != nil {
		t.Fatalf("qr_start failed: %v", err)
	}
	extra, ok := res.(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected qr_start result type: %T", res)
	}
	dataURL, _ := extra["qrDataURL"].(string)
	if !strings.HasPrefix(dataURL, "data:image/png;base64,") {
		t.Fatalf("expected local qrDataURL PNG, got %q", dataURL)
	}

	// Wait until QR confirmation auto-saves token, authorizes user, and auto-starts channel.
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		cfg, _ := mgr.GetChannelConfig("weixin")
		var wxState string
		for _, st := range mgr.StatusList() {
			if st.ID == "weixin" {
				wxState = st.State
			}
		}
		if cfg.Enabled && cfg.Settings["bot_token"] == "wx-bot-tok-xyz" && wxState == "running" && pollCalls.Load() > 0 {
			if len(cfg.AllowedIDs) != 1 || cfg.AllowedIDs[0] != "wx-user-001" {
				t.Fatalf("expected wx-user-001 auto-authorized, got %v", cfg.AllowedIDs)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}

	cfg, _ := mgr.GetChannelConfig("weixin")
	t.Fatalf("timed out waiting for weixin auto-start after QR confirm; cfg=%+v pollCalls=%d", cfg, pollCalls.Load())
}
