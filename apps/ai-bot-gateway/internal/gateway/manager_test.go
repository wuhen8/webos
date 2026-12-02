package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"ai-bot-gateway/internal/webos"
)

type stubChannel struct {
	id string
}

func (s stubChannel) ID() string                    { return s.id }
func (s stubChannel) DisplayName() string           { return s.id }
func (s stubChannel) Description() string           { return s.id }
func (s stubChannel) Fields() []ChannelFieldSchema  { return nil }
func (s stubChannel) ClientContext() webos.ClientContext { return webos.ClientContext{ID: "bot-" + s.id} }
func (s stubChannel) Start(ctx context.Context, cfg ChannelConfig, host *Manager) error {
	<-ctx.Done()
	return ctx.Err()
}
func (s stubChannel) SendText(context.Context, string, string) error        { return nil }
func (s stubChannel) SendMedia(context.Context, string, OutboundMedia) error { return nil }

func TestGatewayConfigHTTPAPIAndRouting(t *testing.T) {
	tmpDir := filepath.Join(os.TempDir(), "webos-abg-test")
	_ = os.RemoveAll(tmpDir)
	defer os.RemoveAll(tmpDir)

	client := webos.NewClient("http://127.0.0.1:8080", "ws://127.0.0.1:8080/api/ws", "tok")
	mgr := NewManager(tmpDir, client)

	// Test AuthorizeOrCheck auto-authorizes first sender and rejects unknown second sender.
	allowed, newly := mgr.AuthorizeOrCheck("telegram", "1001")
	if !allowed || !newly {
		t.Fatalf("expected first user auto-authorized, got allowed=%v newly=%v", allowed, newly)
	}
	allowed2, newly2 := mgr.AuthorizeOrCheck("telegram", "2002")
	if allowed2 || newly2 {
		t.Fatalf("expected unauthorized second user, got allowed=%v newly=%v", allowed2, newly2)
	}

	// Test route binding persistence
	mgr.bindConversation("telegram", "1001", "conv_xyz")
	if got := mgr.getConversationID("telegram", "1001"); got != "conv_xyz" {
		t.Fatalf("expected conv_xyz, got %q", got)
	}
	if target, ok := mgr.lookupRoute("conv_xyz"); !ok || target.ChannelID != "telegram" || target.RouteKey != "1001" {
		t.Fatalf("unexpected reverse lookup: %+v ok=%v", target, ok)
	}

	// Test HTTP control API (/api/state & /api/channels/telegram/logs)
	mgr.LogChannel("telegram", "info", "gateway ready")
	h := NewHTTPHandler(mgr, client)

	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/state, got %d", w.Code)
	}
	var stateResp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &stateResp); err != nil {
		t.Fatalf("unmarshal /api/state: %v", err)
	}
	if _, ok := stateResp["channels"]; !ok {
		t.Fatalf("expected channels in /api/state response: %+v", stateResp)
	}

	// Update config for unknown channel should return 400
	badReq := httptest.NewRequest(http.MethodPut, "/api/channels/unknown/config", bytes.NewBufferString(`{"enabled":true}`))
	badW := httptest.NewRecorder()
	h.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown channel, got %d", badW.Code)
	}
}

func TestPerChannelProxyIsolationAndValidation(t *testing.T) {
	tmpDir := t.TempDir()

	// Spin up target server and two distinct mock proxy servers (one env proxy, one TG custom proxy).
	// Use 127.0.0.1 target URL replaced with a non-loopback host ("example.test") in HTTP requests
	// because Go's http.ProxyFromEnvironment skips localhost/127.0.0.1 automatically.
	var envProxyHits, customProxyHits atomic.Int32

	envProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envProxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("via-env-proxy"))
	}))
	defer envProxy.Close()

	customProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		customProxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("via-custom-proxy"))
	}))
	defer customProxy.Close()

	directTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("direct-ok"))
	}))
	defer directTarget.Close()

	// Simulate host environment variables having HTTP_PROXY and per-channel TG bootstrap proxy.
	t.Setenv("HTTP_PROXY", envProxy.URL)
	t.Setenv("HTTPS_PROXY", envProxy.URL)
	t.Setenv("WEBOS_CFG_TELEGRAM_PROXY", customProxy.URL)

	client := webos.NewClient("http://127.0.0.1:8080", "ws://127.0.0.1:8080/api/ws", "tok")
	mgr := NewManager(tmpDir, client)
	mgr.Register(stubChannel{id: "telegram"})
	mgr.Register(stubChannel{id: "weixin"})
	mgr.Register(stubChannel{id: "feishu"})

	tgCfg, _ := mgr.GetChannelConfig("telegram")
	wxCfg, _ := mgr.GetChannelConfig("weixin")
	fsCfg, _ := mgr.GetChannelConfig("feishu")

	if tgCfg.ProxyMode != ProxyModeCustom || tgCfg.Proxy != customProxy.URL {
		t.Fatalf("expected telegram bootstrapped with custom proxy, got %+v", tgCfg)
	}
	if wxCfg.ProxyMode != ProxyModeDirect || wxCfg.Proxy != "" {
		t.Fatalf("expected weixin isolated as direct without proxy, got %+v", wxCfg)
	}
	if fsCfg.ProxyMode != ProxyModeDirect || fsCfg.Proxy != "" {
		t.Fatalf("expected feishu isolated as direct without proxy, got %+v", fsCfg)
	}

	// Verify weixin direct HTTP client hits target directly and IGNORES HTTP_PROXY env var.
	wxClient := mgr.HTTPClientForChannel(wxCfg, 5*time.Second)
	resp, err := wxClient.Get(directTarget.URL)
	if err != nil {
		t.Fatalf("weixin direct request failed: %v", err)
	}
	_ = resp.Body.Close()
	if envProxyHits.Load() != 0 || customProxyHits.Load() != 0 {
		t.Fatalf("expected weixin direct request to bypass all proxies, envHits=%d customHits=%d", envProxyHits.Load(), customProxyHits.Load())
	}

	// Even when calling an external-looking host, direct transport has Proxy == nil while system transport uses env proxy.
	if tr, ok := wxClient.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatalf("expected weixin transport Proxy to be nil in direct mode")
	}
	tgClient := mgr.HTTPClientForChannel(tgCfg, 5*time.Second)
	if _, err := tgClient.Get("http://api.telegram.test/bot123/getMe"); err != nil {
		t.Fatalf("telegram custom proxy request failed: %v", err)
	}
	if customProxyHits.Load() != 1 || envProxyHits.Load() != 0 {
		t.Fatalf("expected telegram to use custom proxy only, customHits=%d envHits=%d", customProxyHits.Load(), envProxyHits.Load())
	}

	// Verify system mode honors HTTP_PROXY env var.
	sysClient := mgr.HTTPClientForChannel(ChannelConfig{ProxyMode: ProxyModeSystem}, 5*time.Second)
	if _, err := sysClient.Get("http://open.feishu.test/health"); err != nil {
		t.Fatalf("system proxy request failed: %v", err)
	}
	if envProxyHits.Load() != 1 {
		t.Fatalf("expected system mode to hit env proxy, envHits=%d", envProxyHits.Load())
	}

	// Verify WebSocket dialer isolation.
	if d := mgr.WebSocketDialerForChannel(wxCfg, 5*time.Second); d.Proxy != nil {
		t.Fatalf("expected weixin WS dialer Proxy == nil")
	}
	if d := mgr.WebSocketDialerForChannel(tgCfg, 5*time.Second); d.Proxy == nil {
		t.Fatalf("expected telegram WS dialer Proxy != nil")
	}

	// Verify HTTP config endpoint rejects malformed custom proxy URL and accepts valid isolated settings.
	h := NewHTTPHandler(mgr, client)
	badProxyReq := httptest.NewRequest(http.MethodPut, "/api/channels/telegram/config", bytes.NewBufferString(`{"enabled":false,"proxyMode":"custom","proxy":"127.0.0.1:7890"}`))
	badProxyW := httptest.NewRecorder()
	h.ServeHTTP(badProxyW, badProxyReq)
	if badProxyW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for proxy without scheme, got %d (%s)", badProxyW.Code, badProxyW.Body.String())
	}

	okProxyReq := httptest.NewRequest(http.MethodPut, "/api/channels/telegram/config", bytes.NewBufferString(`{"enabled":false,"proxyMode":"custom","proxy":"socks5://127.0.0.1:1080"}`))
	okProxyW := httptest.NewRecorder()
	h.ServeHTTP(okProxyW, okProxyReq)
	if okProxyW.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid socks5 proxy, got %d (%s)", okProxyW.Code, okProxyW.Body.String())
	}
}
