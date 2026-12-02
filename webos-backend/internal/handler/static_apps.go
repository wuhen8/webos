package handler

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"webos-backend/internal/service"

	"github.com/gin-gonic/gin"
)

// WebAppUploadHandler handles zip file upload for static app installation.
func WebAppUploadHandler(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少上传文件"})
		return
	}

	// Size limit: 100MB
	if file.Size > 100<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件大小超过 100MB 限制"})
		return
	}

	// Save to temp file
	tmpFile, err := os.CreateTemp("", "webos-static-upload-*.zip")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建临时文件失败"})
		return
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	if err := c.SaveUploadedFile(file, tmpPath); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存文件失败"})
		return
	}

	manifest, err := service.InstallWebAppFromZip(tmpPath)
	if err != nil {
		log.Printf("[ERROR] 安装应用失败: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{"app": manifest}
	if service.HasExecutable(manifest.Exec, manifest.Binaries) {
		_ = service.SetAppAutostart(manifest.ID, true)
		if err := service.GetProcManager().Start(manifest.ID); err != nil {
			resp["started"] = false
			resp["startError"] = err.Error()
		} else {
			resp["started"] = true
		}
	}

	c.JSON(http.StatusOK, resp)
}

// ServeWebApp serves files for a given app with token auth.
func ServeWebApp(c *gin.Context) {
	appID := c.Param("appId")
	rawFilePath := c.Param("filepath")

	// Validate app ID
	if !service.ValidAppIDRegex.MatchString(appID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid app id"})
		return
	}

	// Clean and validate file path
	filePath := filepath.Clean(strings.TrimPrefix(rawFilePath, "/"))
	if strings.Contains(filePath, "..") {
		c.JSON(http.StatusForbidden, gin.H{"error": "path traversal not allowed"})
		return
	}

	webAppsDir := service.GetWebAppsDir()
	fullPath := filepath.Join(webAppsDir, appID, filePath)

	// Verify the resolved path is within the app directory
	appDir := filepath.Join(webAppsDir, appID)
	if fullPath != appDir && !strings.HasPrefix(fullPath, appDir+string(filepath.Separator)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "path traversal not allowed"})
		return
	}

	info, err := os.Stat(fullPath)
	if os.IsNotExist(err) {
		c.JSON(http.StatusNotFound, gin.H{"error": "file not found"})
		return
	}
	if err == nil && info.IsDir() {
		if !strings.HasSuffix(rawFilePath, "/") {
			target := "/webapps/" + appID + "/" + strings.TrimPrefix(rawFilePath, "/") + "/"
			if c.Request.URL.RawQuery != "" {
				target += "?" + c.Request.URL.RawQuery
			}
			c.Redirect(http.StatusMovedPermanently, target)
			return
		}
		filePath = filepath.ToSlash(filepath.Join(filePath, "index.html"))
		fullPath = filepath.Join(fullPath, "index.html")
		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "file not found"})
			return
		}
	}

	// Set cache headers based on file type
	ext := strings.ToLower(filepath.Ext(filePath))
	if strings.HasPrefix(filePath, "assets/") || strings.HasPrefix(filePath, "assets\\") {
		// Hashed assets — immutable, cache forever
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	} else if filePath == "main.js" || filePath == "manifest.json" || ext == ".html" || ext == ".htm" {
		// Entry points, manifests, and HTML pages — revalidate on open
		c.Header("Cache-Control", "no-cache")
	} else {
		// App sub-assets (JS/CSS/fonts/icons) — cache cleanly across window opens
		c.Header("Cache-Control", "public, max-age=86400")
	}
	c.File(fullPath)
}

// AppProxyHandler forwards authenticated requests from a static app UI to its running external binary.
// ANY /api/apps/:appId/proxy/*filepath
func AppProxyHandler(c *gin.Context) {
	appID := c.Param("appId")
	if !service.ValidAppIDRegex.MatchString(appID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid app id"})
		return
	}

	port, ok := service.GetProcManager().GetAppHTTPPort(appID)
	if !ok || port <= 0 {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "app backend service is not running"})
		return
	}

	target, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	subPath := c.Param("filepath")
	if subPath == "" {
		subPath = "/"
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.URL.Path = subPath
		req.URL.RawPath = ""
		req.Host = target.Host
		req.Header.Del("Authorization")
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, proxyErr error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprintf(w, `{"error":%q}`, proxyErr.Error())
	}
	proxy.ServeHTTP(c.Writer, c.Request)
}
