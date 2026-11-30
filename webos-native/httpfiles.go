package main

import (
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"webos-native/internal/api"
)

// newMultipartUpload builds a multipart request with a text field and a file.
func newMultipartUpload(url, field, value, fileField, fileName string, file io.Reader) (*http.Request, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		_ = mw.WriteField(field, value)
		fw, err := mw.CreateFormFile(fileField, fileName)
		if err == nil {
			_, err = io.Copy(fw, file)
		}
		if cerr := mw.Close(); err == nil {
			err = cerr
		}
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequest("POST", url, pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, nil
}

// downloadURLFor signs a download URL for a file on a node, which the
// browser, the system's player and the HTTP client can fetch.
func (a *app) downloadURLFor(node string, f api.FileInfo) string {
	if a.api == nil {
		return ""
	}
	exp, sign, err := a.api.DownloadSign(node, f.Path)
	if err != nil {
		return ""
	}
	q := url.Values{}
	q.Set("path", f.Path)
	q.Set("exp", itoa(exp))
	q.Set("sign", sign)
	return strings.TrimRight(a.serverURL, "/") + "/api/fs/" + node + "/download?" + q.Encode()
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

// fetchFileAt reads a file's bytes over HTTP.
func (a *app) fetchFileAt(node string, f api.FileInfo) ([]byte, error) {
	u := a.downloadURLFor(node, f)
	if u == "" {
		return nil, &httpError{status: 500, body: "cannot sign the download URL"}
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	resp, err := hc.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, &httpError{status: resp.StatusCode}
	}
	return io.ReadAll(resp.Body)
}

// downloadFileAt streams a remote file to a local path.
func (a *app) downloadFileAt(node string, f api.FileInfo, target string) error {
	u := a.downloadURLFor(node, f)
	if u == "" {
		return &httpError{status: 500, body: "cannot sign the download URL"}
	}
	hc := &http.Client{Timeout: 60 * time.Minute}
	resp, err := hc.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return &httpError{status: resp.StatusCode}
	}
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}

// fileExists reports whether a local path exists.
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

type httpError struct {
	status int
	body   string
}

func (e *httpError) Error() string {
	if e.body != "" {
		return strings.TrimSpace(e.body)
	}
	return http.StatusText(e.status)
}
