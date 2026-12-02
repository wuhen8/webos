package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"webos-backend/internal/storage"

	"github.com/gin-gonic/gin"
)

func TestFsRawWriteAndRangeDownload(t *testing.T) {
	apiToken := setupHandlerTestEnv(t)
	if err := storage.InitDrivers([]storage.StorageNodeDef{
		{ID: "local_1", Name: "local", Type: "local"},
		{ID: "local_raw_test", Name: "test", Type: "local"},
	}); err != nil {
		t.Fatalf("InitDrivers failed: %v", err)
	}

	r := gin.New()
	fsApi := r.Group("/api")
	fsApi.Use(TokenOrJWTAuthMiddleware())
	fsApi.PUT("/fs/:node_id/raw", FsWriteRawHandler)
	r.GET("/api/fs/:node_id/download", FsDownloadHandler)

	dir := t.TempDir()
	binPath := filepath.Join(dir, "sample.bin")
	payload := []byte{0x00, 0x01, 0xFF, 0xFE, 0x80, 'H', 'e', 'l', 'l', 'o', 0x0A, 'W', 'o', 'r', 'l', 'd'}

	// 1. Missing auth is rejected
	unauthPut := httptest.NewRequest(http.MethodPut, "/api/fs/local_raw_test/raw?path="+binPath, bytes.NewReader(payload))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, unauthPut)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", w.Code)
	}

	// 2. Raw binary write via PUT /api/fs/:node_id/raw
	putReq := httptest.NewRequest(http.MethodPut, "/api/fs/local_raw_test/raw?path="+binPath, bytes.NewReader(payload))
	putReq.Header.Set("Authorization", "Bearer "+apiToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, putReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for raw write, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Full binary read via GET /api/fs/:node_id/download
	getFull := httptest.NewRequest(http.MethodGet, "/api/fs/local_raw_test/download?path="+binPath, nil)
	getFull.Header.Set("Authorization", "Bearer "+apiToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, getFull)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), payload) {
		t.Fatalf("full binary mismatch: code=%d body=%v", w.Code, w.Body.Bytes())
	}

	// 4. Range read bytes=0-4
	getHead := httptest.NewRequest(http.MethodGet, "/api/fs/local_raw_test/download?path="+binPath, nil)
	getHead.Header.Set("Authorization", "Bearer "+apiToken)
	getHead.Header.Set("Range", "bytes=0-4")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, getHead)
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), payload[:5]) {
		t.Fatalf("range 0-4 mismatch: code=%d body=%v content-range=%q", w.Code, w.Body.Bytes(), w.Header().Get("Content-Range"))
	}

	// 5. Suffix Range read bytes=-5
	getTail := httptest.NewRequest(http.MethodGet, "/api/fs/local_raw_test/download?path="+binPath, nil)
	getTail.Header.Set("Authorization", "Bearer "+apiToken)
	getTail.Header.Set("Range", "bytes=-5")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, getTail)
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), []byte("World")) {
		t.Fatalf("suffix range mismatch: code=%d body=%q", w.Code, w.Body.String())
	}

	// 6. Empty file write & read
	emptyPath := filepath.Join(dir, "empty.txt")
	putEmpty := httptest.NewRequest(http.MethodPut, "/api/fs/local_raw_test/raw?path="+emptyPath, strings.NewReader(""))
	putEmpty.Header.Set("Authorization", "Bearer "+apiToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, putEmpty)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 writing empty file, got %d", w.Code)
	}

	getEmpty := httptest.NewRequest(http.MethodGet, "/api/fs/local_raw_test/download?path="+emptyPath, nil)
	getEmpty.Header.Set("Authorization", "Bearer "+apiToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, getEmpty)
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("expected empty 200 response, got code=%d len=%d", w.Code, w.Body.Len())
	}

	// 7. Non-seekable stream fallback Range support
	streamRec := httptest.NewRecorder()
	streamReq := httptest.NewRequest(http.MethodGet, "/stream", nil)
	streamReq.Header.Set("Range", "bytes=6-10")
	if err := serveStreamWithRange(streamRec, streamReq, strings.NewReader("0123456789abcdef"), 16); err != nil {
		t.Fatalf("serveStreamWithRange failed: %v", err)
	}
	if streamRec.Code != http.StatusPartialContent || streamRec.Body.String() != "6789a" || streamRec.Header().Get("Content-Range") != "bytes 6-10/16" {
		t.Fatalf("unexpected non-seekable range response: code=%d body=%q cr=%q", streamRec.Code, streamRec.Body.String(), streamRec.Header().Get("Content-Range"))
	}
}
