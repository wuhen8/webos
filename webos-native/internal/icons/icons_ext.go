// Package icons provides the SVG icons the native client draws, parsed once
// from the Lucide set (ISC license, see LICENSE in this directory).
package icons

import (
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

var (
	mu     sync.Mutex
	parsed = map[string]*ui.SVG{}
)

// Get returns the icon named name, or a dot if there is no such icon.
// The result is parsed once and shared by every view.
func Get(name string) *ui.SVG {
	mu.Lock()
	defer mu.Unlock()
	if s, ok := parsed[name]; ok {
		return s
	}
	body, ok := raw[name]
	if !ok {
		body = raw["circle"]
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`
	s, err := ui.ParseSVG([]byte(svg))
	if err != nil {
		s = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="1" fill="currentColor"/></svg>`))
	}
	parsed[name] = s
	return s
}

// Has reports whether the set has an icon named name.
func Has(name string) bool {
	_, ok := raw[name]
	return ok
}

// FileIcon returns the icon that suits a file name and extension.
func FileIcon(name, ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	switch ext {
	case "png", "jpg", "jpeg", "gif", "webp", "bmp", "svg", "ico", "avif", "heic":
		return "file-image"
	case "mp3", "wav", "flac", "ogg", "m4a", "aac", "opus", "wma":
		return "file-audio"
	case "mp4", "mkv", "avi", "mov", "webm", "flv", "wmv", "m4v":
		return "file-video"
	case "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "zst":
		return "file-archive"
	case "go", "js", "ts", "tsx", "jsx", "py", "rs", "java", "c", "cpp", "h", "hpp",
		"sh", "bash", "zsh", "fish", "rb", "php", "cs", "kt", "swift", "lua", "sql",
		"html", "css", "scss", "less", "vue", "svelte", "json", "yaml", "yml", "toml",
		"xml", "ini", "conf", "env", "dockerfile", "makefile":
		return "file-code"
	case "txt", "md", "markdown", "rst", "log", "csv", "tsv":
		return "file-text"
	}
	if strings.HasPrefix(name, ".") {
		return "file"
	}
	return "file"
}
