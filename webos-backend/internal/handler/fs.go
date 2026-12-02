package handler

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"webos-backend/internal/auth"
	"webos-backend/internal/response"
	"webos-backend/internal/service"

	"github.com/gin-gonic/gin"
)

var fileSvc = service.NewFileService()

// FsUploadHandler handles POST /api/fs/:node_id/upload
func FsUploadHandler(c *gin.Context) {
	nodeID := c.Param("node_id")
	path := c.PostForm("path")
	if path == "" {
		path = "/"
	}

	file, err := c.FormFile("file")
	if err != nil {
		response.Error(c, http.StatusBadRequest, 400, "文件上传参数错误")
		return
	}

	src, err := file.Open()
	if err != nil {
		response.InternalError(c, "文件打开失败", err)
		return
	}
	defer src.Close()

	uploadPath, err := fileSvc.Upload(nodeID, path, file.Filename, src, file.Size, nil)
	if err != nil {
		response.InternalError(c, "文件上传失败", err)
		return
	}

	response.SuccessMsg(c, gin.H{"path": uploadPath}, "File uploaded successfully")
}

// FsDownloadHandler handles GET /api/fs/:node_id/download
func FsDownloadHandler(c *gin.Context) {
	nodeID := c.Param("node_id")
	path := c.Query("path")

	if path == "" {
		response.Error(c, http.StatusBadRequest, 400, "Path is required")
		return
	}

	// Auth: try Authorization header (JWT or API token) first, then URL signature
	if tokenString, ok := extractBearerToken(c.GetHeader("Authorization")); ok {
		if _, _, valid := validateJWTOrAPIToken(tokenString); valid {
			goto authorized
		}
	}
	// Fallback: check URL signature
	{
		expStr := c.Query("exp")
		sign := c.Query("sign")
		if expStr == "" || sign == "" || !auth.ValidateDownloadSign(nodeID, path, expStr, sign) {
			response.Error(c, http.StatusUnauthorized, 401, "Unauthorized")
			c.Abort()
			return
		}
	}

authorized:
	reader, info, err := fileSvc.Download(nodeID, path)
	if err != nil {
		response.InternalError(c, "文件下载失败", err)
		return
	}
	defer reader.Close()

	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Content-Disposition", fmt.Sprintf("inline; filename*=UTF-8''%s", url.PathEscape(info.Name)))
	if rs, ok := reader.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, info.Name, info.ModifiedTime, rs)
		return
	}

	if err := serveStreamWithRange(c.Writer, c.Request, reader, info.Size); err != nil {
		// Response headers may already be written; ignore truncated client disconnects
		_ = err
	}
}

// FsWriteRawHandler handles PUT /api/fs/:node_id/raw for raw binary/text writes.
func FsWriteRawHandler(c *gin.Context) {
	nodeID := c.Param("node_id")
	path := c.Query("path")
	if path == "" {
		response.Error(c, http.StatusBadRequest, 400, "Path is required")
		return
	}
	defer c.Request.Body.Close()

	written, err := fileSvc.WriteStream(nodeID, path, c.Request.Body, c.Request.ContentLength)
	if err != nil {
		response.InternalError(c, "写入文件失败", err)
		return
	}

	response.Success(c, gin.H{"path": path, "size": written})
}

func serveStreamWithRange(w http.ResponseWriter, req *http.Request, reader io.Reader, size int64) error {
	rangeHdr := strings.TrimSpace(req.Header.Get("Range"))
	if rangeHdr == "" || size < 0 {
		if size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		_, err := io.Copy(w, reader)
		return err
	}

	start, end, ok := parseSingleByteRange(rangeHdr, size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return nil
	}

	if start > 0 {
		if _, err := io.CopyN(io.Discard, reader, start); err != nil {
			return err
		}
	}
	length := end - start + 1
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(http.StatusPartialContent)
	_, err := io.CopyN(w, reader, length)
	return err
}

func parseSingleByteRange(header string, size int64) (int64, int64, bool) {
	if size <= 0 || !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, 0, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])
	if startStr == "" {
		suffix, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix >= size {
			return 0, size - 1, true
		}
		return size - suffix, size - 1, true
	}

	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	if endStr == "" {
		return start, size - 1, true
	}
	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || end < start {
		return 0, 0, false
	}
	if end >= size {
		end = size - 1
	}
	return start, end, true
}

// FsDownloadSignHandler handles GET /api/fs/:node_id/download/sign
func FsDownloadSignHandler(c *gin.Context) {
	nodeID := c.Param("node_id")
	path := c.Query("path")

	if path == "" {
		response.Error(c, http.StatusBadRequest, 400, "Path is required")
		return
	}

	exp, sign := auth.GenerateDownloadSign(nodeID, path, 6*60*60)
	response.Success(c, gin.H{"exp": exp, "sign": sign})
}

// FsPresignHandler handles GET /api/fs/:node_id/presign (kept for direct URL access)
func FsPresignHandler(c *gin.Context) {
	nodeID := c.Param("node_id")
	path := c.Query("path")

	if path == "" {
		response.Error(c, http.StatusBadRequest, 400, "Path is required")
		return
	}

	method := c.DefaultQuery("method", "GET")
	expires := 6 * time.Hour

	var presignURL string
	var err error

	switch method {
	case "GET":
		presignURL, err = fileSvc.PresignGetURL(nodeID, path, expires)
	case "PUT":
		presignURL, err = fileSvc.PresignPutURL(nodeID, path, expires)
	default:
		response.Error(c, http.StatusBadRequest, 400, "method must be GET or PUT")
		return
	}

	if err != nil {
		response.InternalError(c, "生成预签名URL失败", err)
		return
	}

	response.Success(c, gin.H{
		"url":    presignURL,
		"method": method,
	})
}
