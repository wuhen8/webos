package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"webos-backend/internal/ai"
	"webos-backend/internal/auth"
	"webos-backend/internal/database"
	"webos-backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

var handlerTestInitOnce sync.Once

func setupHandlerTestEnv(t *testing.T) string {
	t.Helper()
	gin.SetMode(gin.TestMode)

	handlerTestInitOnce.Do(func() {
		tmpDir := filepath.Join(os.TempDir(), "webos-handler-tests")
		_ = os.RemoveAll(tmpDir)
		if err := database.Init(tmpDir); err != nil {
			t.Fatalf("database.Init failed: %v", err)
		}
		InitAI()
		service.RegisterChannels()
	})

	row, err := database.CreateAPIToken("test-bot", 0)
	if err != nil {
		t.Fatalf("CreateAPIToken failed: %v", err)
	}
	return row.Token
}

func TestTokenAndJWTMiddlewares(t *testing.T) {
	apiToken := setupHandlerTestEnv(t)
	jwtToken, err := auth.GenerateToken("admin")
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	r := gin.New()
	r.GET("/jwt-only", JWTAuthMiddleware(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	r.GET("/token-or-jwt", TokenOrJWTAuthMiddleware(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"authType": c.GetString("authType"),
			"username": c.GetString("username"),
		})
	})

	// API token should be rejected on JWT-only endpoints.
	req := httptest.NewRequest(http.MethodGet, "/jwt-only", nil)
	req.Header.Set("Authorization", "Bearer "+apiToken)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for api token on jwt-only route, got %d", w.Code)
	}

	// API token should be accepted on TokenOrJWT endpoints.
	req = httptest.NewRequest(http.MethodGet, "/token-or-jwt", nil)
	req.Header.Set("Authorization", "Bearer "+apiToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for api token on token-or-jwt route, got %d", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if body["authType"] != "api_token" || body["username"] != "" {
		t.Fatalf("unexpected auth metadata for api token: %+v", body)
	}

	// JWT should be accepted on both.
	req = httptest.NewRequest(http.MethodGet, "/token-or-jwt", nil)
	req.Header.Set("Authorization", "Bearer "+jwtToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for jwt on token-or-jwt route, got %d", w.Code)
	}
	body = map[string]string{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if body["authType"] != "jwt" || body["username"] != "admin" {
		t.Fatalf("unexpected auth metadata for jwt: %+v", body)
	}
	// Test FsDownloadHandler rejects missing auth and accepts API token past auth check.
	dlRouter := gin.New()
	dlRouter.GET("/api/fs/:node_id/download", FsDownloadHandler)

	dlNoAuth := httptest.NewRequest(http.MethodGet, "/api/fs/local_1/download?path=/nonexistent", nil)
	wNoAuth := httptest.NewRecorder()
	dlRouter.ServeHTTP(wNoAuth, dlNoAuth)
	if wNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth on FsDownloadHandler, got %d", wNoAuth.Code)
	}

	dlWithToken := httptest.NewRequest(http.MethodGet, "/api/fs/local_1/download?path=/nonexistent", nil)
	dlWithToken.Header.Set("Authorization", "Bearer "+apiToken)
	wWithToken := httptest.NewRecorder()
	dlRouter.ServeHTTP(wWithToken, dlWithToken)
	if wWithToken.Code == http.StatusUnauthorized {
		t.Fatalf("expected API token to pass auth on FsDownloadHandler, got 401")
	}
}

func TestUnifiedWSAPITokenAndClientContext(t *testing.T) {
	apiToken := setupHandlerTestEnv(t)

	srv := httptest.NewServer(http.HandlerFunc(HandleUnifiedWS))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	dialAndAuth := func() (*websocket.Conn, string) {
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatalf("ws dial failed: %v", err)
		}
		if err := conn.WriteJSON(map[string]interface{}{
			"jsonrpc": "2.0",
			"method":  "auth",
			"params":  map[string]string{"token": apiToken},
		}); err != nil {
			t.Fatalf("write auth failed: %v", err)
		}
		var authResp struct {
			Method string `json:"method"`
			Params struct {
				Status string `json:"status"`
				Data   struct {
					AuthType string `json:"authType"`
					ConnID   string `json:"connId"`
				} `json:"data"`
			} `json:"params"`
		}
		if err := conn.ReadJSON(&authResp); err != nil {
			t.Fatalf("read auth response failed: %v", err)
		}
		if authResp.Method != "auth" || authResp.Params.Status != "ok" {
			t.Fatalf("unexpected auth response: %+v", authResp)
		}
		if authResp.Params.Data.AuthType != "api_token" {
			t.Fatalf("expected authType=api_token, got %q", authResp.Params.Data.AuthType)
		}
		// Drain initial chat.status_update notification
		var initEvt map[string]interface{}
		_ = conn.ReadJSON(&initEvt)
		return conn, authResp.Params.Data.ConnID
	}

	conn1, connID1 := dialAndAuth()
	defer conn1.Close()

	// Test ping
	if err := conn1.WriteJSON(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      "ping_1",
		"method":  "ping",
		"params":  map[string]interface{}{},
	}); err != nil {
		t.Fatalf("write ping failed: %v", err)
	}
	var pingResp struct {
		ID     string                 `json:"id"`
		Result map[string]interface{} `json:"result"`
	}
	if err := conn1.ReadJSON(&pingResp); err != nil {
		t.Fatalf("read ping failed: %v", err)
	}
	if pingResp.ID != "ping_1" || pingResp.Result["ok"] != true {
		t.Fatalf("unexpected ping response: %+v", pingResp)
	}

	// Register external bot client context
	const botClientID = "ext-feishu-bot"
	if err := conn1.WriteJSON(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      "reg_1",
		"method":  "client_context.register",
		"params": map[string]interface{}{
			"id":           botClientID,
			"platform":     "feishu",
			"displayName":  "Feishu External Bot",
			"capabilities": []string{"markdown"},
			"systemHint":   "Reply concisely",
		},
	}); err != nil {
		t.Fatalf("write client_context.register failed: %v", err)
	}
	var regResp struct {
		ID     string            `json:"id"`
		Result map[string]string `json:"result"`
	}
	if err := conn1.ReadJSON(&regResp); err != nil {
		t.Fatalf("read register response failed: %v", err)
	}
	if regResp.ID != "reg_1" || regResp.Result["sinkId"] != botClientID+"#"+connID1 {
		t.Fatalf("unexpected register response: %+v", regResp)
	}

	if cc := ai.GetClientContext(botClientID); cc == nil || cc.Platform != "feishu" {
		t.Fatalf("expected registered ClientContext in registry, got %+v", cc)
	}

	// Directed notify to botClientID should reach conn1
	if ok := chatSvc.GetBroadcastSink().SendToSystemEvent(botClientID, "system.notify", map[string]string{"message": "hello bot"}); !ok {
		t.Fatalf("expected SendToSystemEvent(%q) to succeed", botClientID)
	}
	var notifyEvt struct {
		Method string            `json:"method"`
		Params map[string]string `json:"params"`
	}
	if err := conn1.ReadJSON(&notifyEvt); err != nil {
		t.Fatalf("read targeted notify failed: %v", err)
	}
	if notifyEvt.Method != "system.notify" || notifyEvt.Params["message"] != "hello bot" {
		t.Fatalf("unexpected notify event: %+v", notifyEvt)
	}

	// Connect a second instance sharing the same botClientID (reconnect overlap test)
	conn2, _ := dialAndAuth()
	defer conn2.Close()
	if err := conn2.WriteJSON(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      "reg_2",
		"method":  "client_context.register",
		"params": map[string]interface{}{
			"id":       botClientID,
			"platform": "feishu",
		},
	}); err != nil {
		t.Fatalf("write conn2 register failed: %v", err)
	}
	var regResp2 map[string]interface{}
	if err := conn2.ReadJSON(&regResp2); err != nil {
		t.Fatalf("read conn2 register response failed: %v", err)
	}

	// Closing conn1 should NOT unregister botClientID while conn2 is active.
	conn1.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		active := false
		for _, id := range chatSvc.GetBroadcastSink().SinkIDs() {
			if id == botClientID+"#"+connID1 {
				active = true
				break
			}
		}
		if !active || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cc := ai.GetClientContext(botClientID); cc == nil {
		t.Fatalf("expected ClientContext %q to remain registered while conn2 is open", botClientID)
	}
}

func TestWSSinkOnDoneIncludesFullText(t *testing.T) {
	var got map[string]interface{}
	s := &wsSink{
		writeJSON: func(v interface{}) error {
			raw, err := json.Marshal(v)
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, &got)
		},
	}

	s.OnDone("conv_123", "complete reply", ai.TokenUsage{ContextTokens: 10, ResponseTokens: 20})
	params, ok := got["params"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected params map, got %+v", got)
	}
	if params["conversationId"] != "conv_123" || params["fullText"] != "complete reply" {
		t.Fatalf("unexpected chat.done params: %+v", params)
	}
}

func TestServeWebAppDirectoryIndex(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dataDir := t.TempDir()
	t.Setenv("WEBOS_DATA_DIR", dataDir)

	appRoot := filepath.Join(service.GetWebAppsDir(), "vibeoffice")
	quireDir := filepath.Join(appRoot, "quire")
	if err := os.MkdirAll(quireDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appRoot, "index.html"), []byte("root-index"), 0644); err != nil {
		t.Fatalf("write root index failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(quireDir, "index.html"), []byte("quire-index"), 0644); err != nil {
		t.Fatalf("write quire index failed: %v", err)
	}

	r := gin.New()
	r.GET("/webapps/:appId/*filepath", ServeWebApp)

	// Directory with trailing slash serves index.html cleanly with 200 OK
	reqRoot := httptest.NewRequest(http.MethodGet, "/webapps/vibeoffice/", nil)
	wRoot := httptest.NewRecorder()
	r.ServeHTTP(wRoot, reqRoot)
	if wRoot.Code != http.StatusOK || wRoot.Body.String() != "root-index" {
		t.Fatalf("expected 200 root-index, got %d %q", wRoot.Code, wRoot.Body.String())
	}

	reqQuire := httptest.NewRequest(http.MethodGet, "/webapps/vibeoffice/quire/", nil)
	wQuire := httptest.NewRecorder()
	r.ServeHTTP(wQuire, reqQuire)
	if wQuire.Code != http.StatusOK || wQuire.Body.String() != "quire-index" {
		t.Fatalf("expected 200 quire-index, got %d %q", wQuire.Code, wQuire.Body.String())
	}

	// Directory without trailing slash redirects cleanly once with query preserved
	reqNoSlash := httptest.NewRequest(http.MethodGet, "/webapps/vibeoffice/quire?new=1", nil)
	wNoSlash := httptest.NewRecorder()
	r.ServeHTTP(wNoSlash, reqNoSlash)
	if wNoSlash.Code != http.StatusMovedPermanently || wNoSlash.Header().Get("Location") != "/webapps/vibeoffice/quire/?new=1" {
		t.Fatalf("expected 301 to /webapps/vibeoffice/quire/?new=1, got %d loc=%q", wNoSlash.Code, wNoSlash.Header().Get("Location"))
	}

	// Sub-resources (JS/CSS/fonts) should be cacheable instead of no-store
	jsDir := filepath.Join(quireDir, "js")
	if err := os.MkdirAll(jsDir, 0755); err != nil {
		t.Fatalf("mkdir js failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(jsDir, "app.js"), []byte("console.log(1)"), 0644); err != nil {
		t.Fatalf("write app.js failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appRoot, "main.js"), []byte("export function mount(){}"), 0644); err != nil {
		t.Fatalf("write main.js failed: %v", err)
	}

	reqJS := httptest.NewRequest(http.MethodGet, "/webapps/vibeoffice/quire/js/app.js", nil)
	wJS := httptest.NewRecorder()
	r.ServeHTTP(wJS, reqJS)
	if wJS.Code != http.StatusOK || wJS.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("expected cacheable sub-asset, got code=%d cache=%q", wJS.Code, wJS.Header().Get("Cache-Control"))
	}

	reqMain := httptest.NewRequest(http.MethodGet, "/webapps/vibeoffice/main.js", nil)
	wMain := httptest.NewRecorder()
	r.ServeHTTP(wMain, reqMain)
	if wMain.Code != http.StatusOK || wMain.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected no-cache for main.js, got code=%d cache=%q", wMain.Code, wMain.Header().Get("Cache-Control"))
	}
}
