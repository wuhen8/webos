// Package api holds the typed WebOS backend operations the native client uses.
// Each method mirrors a JSON-RPC method of the unified WebSocket, or an HTTP
// endpoint for binary transfers.
package api

import (
	"encoding/json"
	"fmt"
	"time"

	"webos-native/internal/rpc"
)

// Client is the typed API over an rpc.Client.
type Client struct {
	RPC *rpc.Client
}

func New(c *rpc.Client) *Client { return &Client{RPC: c} }

// ---------- DTOs ----------

// FileInfo is one entry of a directory listing (storage.FileInfo).
type FileInfo struct {
	Name          string    `json:"name"`
	Path          string    `json:"path"`
	IsDir         bool      `json:"isDir"`
	Size          int64     `json:"size"`
	Extension     string    `json:"extension"`
	ModifiedTime  time.Time `json:"modifiedTime"`
	ItemCount     *int      `json:"itemCount,omitempty"`
	IsSymlink     bool      `json:"isSymlink,omitempty"`
	SymlinkTarget string    `json:"symlinkTarget,omitempty"`
}

// ListPagedResult is a page of a directory listing.
type ListPagedResult struct {
	Files      []FileInfo `json:"files"`
	NextCursor string     `json:"nextCursor"`
	HasMore    bool       `json:"hasMore"`
	Total      int        `json:"total"`
}

// StorageNode is one configured storage backend.
type StorageNode struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Config map[string]any `json:"config"`
}

// SidebarItem is an entry of the sidebar tree.
type SidebarItem struct {
	ID       string         `json:"id"`
	ParentID *string        `json:"parentId"`
	Name     string         `json:"name"`
	Icon     string         `json:"icon"`
	Path     *string        `json:"path"`
	NodeID   string         `json:"nodeId"`
	Sort     int            `json:"sortOrder"`
	Children []*SidebarItem `json:"children,omitempty"`
}

// Container is a Docker container with live stats.
type Container struct {
	ID             string  `json:"id"`
	ShortID        string  `json:"shortId"`
	Name           string  `json:"name"`
	Image          string  `json:"image"`
	Command        string  `json:"command"`
	State          string  `json:"state"`
	Status         string  `json:"status"`
	CreatedAt      int64   `json:"createdAt"`
	Ports          string  `json:"ports"`
	Networks       string  `json:"networks"`
	ComposeProject string  `json:"composeProject,omitempty"`
	CPUPercent     float64 `json:"cpuPercent"`
	MemUsage       uint64  `json:"memUsage"`
	MemLimit       uint64  `json:"memLimit"`
	MemPercent     float64 `json:"memPercent"`
	NetRx          uint64  `json:"netRx"`
	NetTx          uint64  `json:"netTx"`
	BlockRead      uint64  `json:"blockRead"`
	BlockWrite     uint64  `json:"blockWrite"`
	PIDs           uint64  `json:"pids"`
}

// Image is a Docker image.
type Image struct {
	ID         string `json:"id"`
	ShortID    string `json:"shortId"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Size       int64  `json:"size"`
	CreatedAt  int64  `json:"createdAt"`
}

// ComposeProject is a Docker Compose project.
type ComposeProject struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	ConfigFile string `json:"configFile"`
	ProjectDir string `json:"projectDir"`
	Source     string `json:"source"`
}

// Network is a Docker network.
type Network struct {
	ID         string `json:"id"`
	ShortID    string `json:"shortId"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Scope      string `json:"scope"`
	Subnet     string `json:"subnet"`
	Gateway    string `json:"gateway"`
	Containers int    `json:"containers"`
	Internal   bool   `json:"internal"`
	CreatedAt  string `json:"createdAt"`
}

// Volume is a Docker volume.
type Volume struct {
	Name       string         `json:"name"`
	Driver     string         `json:"driver"`
	Mountpoint string         `json:"mountpoint"`
	CreatedAt  string         `json:"createdAt"`
	Labels     map[string]any `json:"labels"`
	Scope      string         `json:"scope"`
}

// Task is a background task.
type Task struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Progress float64  `json:"progress"`
	Message  string   `json:"message"`
	Error    string   `json:"error"`
	Silent   bool     `json:"silent"`
	Channels []string `json:"refreshChannels"`
}

// ChatMessage is a stored conversation message. The backend marshals rows
// with exported Go field names.
type ChatMessage struct {
	ID             int64  `json:"ID"`
	ConversationID string `json:"ConversationID"`
	Role           string `json:"Role"`
	Content        string `json:"Content"`
	CreatedAt      int64  `json:"CreatedAt"`
}

// Conversation is a stored conversation.
type Conversation struct {
	ID         string `json:"ID"`
	Title      string `json:"Title"`
	ProviderID string `json:"ProviderID"`
	Model      string `json:"Model"`
	CreatedAt  int64  `json:"CreatedAt"`
	UpdatedAt  int64  `json:"UpdatedAt"`
}

// ---------- Files ----------

func (a *Client) List(nodeID, path string) ([]FileInfo, error) {
	var out []FileInfo
	err := a.RPC.Call("fs.list", map[string]any{"nodeId": nodeID, "path": path}, &out)
	return out, err
}

func (a *Client) Read(nodeID, path string) (string, error) {
	var out struct {
		Content string `json:"content"`
	}
	err := a.RPC.Call("fs.read", map[string]any{"nodeId": nodeID, "path": path}, &out)
	return out.Content, err
}

func (a *Client) Write(nodeID, path, content string) error {
	return a.RPC.Call("fs.write", map[string]any{"nodeId": nodeID, "path": path, "content": content}, nil)
}

func (a *Client) Mkdir(nodeID, path, name string) error {
	return a.RPC.Call("fs.mkdir", map[string]any{"nodeId": nodeID, "path": path, "name": name}, nil)
}

func (a *Client) Create(nodeID, path, name string) error {
	return a.RPC.Call("fs.create", map[string]any{"nodeId": nodeID, "path": path, "name": name}, nil)
}

func (a *Client) Delete(nodeID string, paths []string) error {
	return a.RPC.Call("fs.delete", map[string]any{"nodeId": nodeID, "paths": paths}, nil)
}

func (a *Client) Rename(nodeID, path, oldName, newName string) error {
	return a.RPC.Call("fs.rename", map[string]any{"nodeId": nodeID, "path": path, "oldName": oldName, "newName": newName}, nil)
}

func (a *Client) Copy(nodeID string, paths []string, to, dstNodeID string) error {
	return a.RPC.Call("fs.copy", map[string]any{"nodeId": nodeID, "paths": paths, "to": to, "dstNodeId": dstNodeID}, nil)
}

func (a *Client) Move(nodeID string, paths []string, to, dstNodeID string) error {
	return a.RPC.Call("fs.move", map[string]any{"nodeId": nodeID, "paths": paths, "to": to, "dstNodeId": dstNodeID}, nil)
}

func (a *Client) Search(nodeID, path, keyword string) ([]FileInfo, error) {
	var out []FileInfo
	err := a.RPC.Call("fs.search", map[string]any{"nodeId": nodeID, "path": path, "keyword": keyword}, &out)
	return out, err
}

// ListPaged is one page of a large directory: the files, the cursor of the
// page after it, and whether there is one.
func (a *Client) ListPaged(nodeID, path string, limit int, cursor string) (ListPagedResult, error) {
	var out ListPagedResult
	params := map[string]any{"nodeId": nodeID, "path": path, "limit": limit}
	if cursor != "" {
		params["cursor"] = cursor
	}
	err := a.RPC.Call("fs.list", params, &out)
	return out, err
}

// DirSize is what fs.stat_size reports of a folder.
type DirSize struct {
	Size  int64 `json:"size"`
	Count int   `json:"itemCount"`
}

// Stat asks the server to measure a folder, which pushes fs.stat_size with
// the answer, as the web UI's details panel does.
func (a *Client) Stat(nodeID, path string) (FileInfo, error) {
	var out FileInfo
	err := a.RPC.Call("fs.stat", map[string]any{"nodeId": nodeID, "path": path}, &out)
	return out, err
}

// Watch subscribes to the changes of a folder: the server pushes fs.watch
// with the new listing whenever it changes.
func (a *Client) Watch(nodeID, path string) error {
	return a.RPC.Notify("fs.watch", map[string]any{"nodeId": nodeID, "path": path})
}

func (a *Client) Unwatch(nodeID, path string) error {
	return a.RPC.Notify("fs.unwatch", map[string]any{"nodeId": nodeID, "path": path})
}

// TrashItem is one entry of the server's trash.
type TrashItem struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	OriginalPath string `json:"originalPath"`
	IsDir        bool   `json:"isDir"`
	Size         int64  `json:"size"`
	DeletedAt    int64  `json:"deletedAt"`
}

func (a *Client) TrashList(nodeID string) ([]TrashItem, error) {
	var out []TrashItem
	err := a.RPC.Call("fs.trash_list", map[string]any{"nodeId": nodeID}, &out)
	return out, err
}

func (a *Client) TrashRestore(nodeID string, ids []string) ([]string, error) {
	var out struct {
		Restored []string `json:"restored"`
	}
	err := a.RPC.Call("fs.trash_restore", map[string]any{"nodeId": nodeID, "trashIds": ids}, &out)
	return out.Restored, err
}

func (a *Client) TrashDelete(nodeID string, ids []string) error {
	return a.RPC.Call("fs.trash_delete", map[string]any{"nodeId": nodeID, "trashIds": ids}, nil)
}

func (a *Client) TrashEmpty(nodeID string) error {
	return a.RPC.Call("fs.trash_empty", map[string]any{"nodeId": nodeID}, nil)
}

// Compress packs paths into one archive, in the background: the task
// manager reports its progress, and fs.watch shows it arrive.
func (a *Client) Compress(nodeID string, paths []string, output string) error {
	return a.RPC.Call("fs.compress", map[string]any{"nodeId": nodeID, "paths": paths, "output": output}, nil)
}

// Extract unpacks an archive into dest, in the background. An encrypted
// archive without its password, or with a wrong one, fails with code
// 4010 or 4011.
func (a *Client) Extract(nodeID, path, dest, password string) error {
	return a.RPC.Call("fs.extract", map[string]any{
		"nodeId": nodeID, "path": path, "dest": dest, "password": password,
	}, nil)
}

// CheckPassword reports whether an archive needs a password to open.
func (a *Client) CheckPassword(nodeID, path string) (bool, error) {
	var out struct {
		NeedsPassword bool `json:"needsPassword"`
	}
	err := a.RPC.Call("fs.check_password", map[string]any{"nodeId": nodeID, "path": path}, &out)
	return out.NeedsPassword, err
}

// OfflineDownload asks the server to fetch URLs into a folder itself, in
// the background: the task manager reports each one's progress.
func (a *Client) OfflineDownload(nodeID, path string, urls []string) error {
	return a.RPC.Call("fs.offline_download", map[string]any{"nodeId": nodeID, "path": path, "urls": urls}, nil)
}

// ShareCreate makes a public link to a file, lasting expireSeconds (0 for
// one that does not expire), and returns its token and, when the node has
// a public address, the URL to share.
func (a *Client) ShareCreate(nodeID, path string, expireSeconds int64) (token, url string, err error) {
	var out struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	err = a.RPC.Call("share.create", map[string]any{
		"nodeId": nodeID, "path": path, "expireSeconds": expireSeconds,
	}, &out)
	return out.Token, out.URL, err
}

// DownloadSign returns the signature that lets a plain HTTP URL download a file.
func (a *Client) DownloadSign(nodeID, path string) (exp int64, sign string, err error) {
	var out struct {
		Exp  int64  `json:"exp"`
		Sign string `json:"sign"`
	}
	err = a.RPC.Call("fs.download_sign", map[string]any{"nodeId": nodeID, "path": path}, &out)
	return out.Exp, out.Sign, err
}

// ---------- Settings ----------

func (a *Client) StorageNodes() ([]StorageNode, error) {
	var out []StorageNode
	err := a.RPC.Call("settings.storage_node_list", nil, &out)
	return out, err
}

func (a *Client) Preferences() (map[string]any, error) {
	var out map[string]any
	err := a.RPC.Call("settings.preferences_get", nil, &out)
	return out, err
}

func (a *Client) SavePreferences(prefs map[string]any) error {
	return a.RPC.Call("settings.preferences_save", map[string]any{"prefs": prefs}, nil)
}

// ---------- Docker ----------

func (a *Client) DockerCheck() (bool, error) {
	var out struct {
		Available bool `json:"available"`
	}
	err := a.RPC.Call("docker.check", nil, &out)
	return out.Available, err
}

func (a *Client) ContainerLogs(id, tail string) (string, error) {
	var out struct {
		Logs string `json:"logs"`
	}
	err := a.RPC.Call("docker.container_logs", map[string]any{"data": id, "tail": tail}, &out)
	return out.Logs, err
}

// Exec runs a shell command on the server, in the background when bg is true.
func (a *Client) Exec(command string, bg bool, title string, refresh []string) error {
	params := map[string]any{"command": command}
	if bg {
		params["background"] = true
		params["title"] = title
		if len(refresh) > 0 {
			params["refreshChannels"] = refresh
		}
	}
	return a.RPC.Call("system.exec", params, nil)
}

// ---------- Chat ----------

func (a *Client) ChatSend(conversationID, content, providerID, model string) error {
	// chat.send streams its reply as notifications; the call itself returns
	// nothing, so a short timeout is not needed here.
	return a.RPC.Notify("chat.send", map[string]any{
		"conversationId": conversationID,
		"messageContent": content,
		"providerId":     providerID,
		"model":          model,
	})
}

func (a *Client) ChatHistory() ([]Conversation, error) {
	var out []Conversation
	err := a.RPC.Call("chat.history", nil, &out)
	return out, err
}

func (a *Client) ChatMessages(conversationID string) ([]ChatMessage, error) {
	var out []ChatMessage
	err := a.RPC.Call("chat.messages", map[string]any{"conversationId": conversationID}, &out)
	return out, err
}

func (a *Client) ChatStop(conversationID string) error {
	return a.RPC.Call("chat.stop", map[string]any{"conversationId": conversationID}, nil)
}

// ---------- helpers ----------

// JSON round-trips a value, for notification params whose shape varies.
func JSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// ErrorMessage extracts a readable message from an error.
func ErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	var re *rpc.Error
	if ok := asRPCError(err, &re); ok {
		return re.Message
	}
	return err.Error()
}

func asRPCError(err error, target **rpc.Error) bool {
	if e, ok := err.(*rpc.Error); ok {
		*target = e
		return true
	}
	return false
}

// Sprintf is a tiny helper for building command strings safely.
func Sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
