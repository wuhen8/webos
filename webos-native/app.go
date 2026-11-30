package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/rpc"
)

// app is the native client's state. One app drives one window.
type app struct {
	store *Store
	win   winHandle

	// connection
	serverURL string
	token     string
	client    *rpc.Client
	api       *api.Client

	// session
	phase    phase
	username string
	loginPwd    string
	setupPwd    string
	setupConfirm string
	needSetup   bool
	loginErr    string
	busy        bool

	// navigation
	section string

	// files: each file manager window keeps its own fmState, which
	// fmState() returns for the window that is focused. nodeID and cwd
	// are where the last focused one was, for the parts of the app that
	// act outside the file manager.
	files  map[uint64]*fmState
	nodeID string
	cwd    string

	// the desktop: its windows, and the file manager state the frame
	// draws, with a spare one for the parts of the app acting outside a
	// file window.
	desk    *desktop
	curFM   *fmState
	looseFM *fmState
	lastW   float32
	lastH   float32
	wallpaper string

	// the desktop's own contents: the icons of ~/Desktop, where the user
	// put each, the choice among them, and the widgets.
	deskFiles        []api.FileInfo
	deskLoaded       bool
	deskLoading      bool
	deskWatchOn      bool
	deskPos          map[string][2]float32
	deskSel          ui.Selection[string]
	deskOwnsKeys     bool
	deskMarqueeOn    bool
	deskMarqueeMoved bool
	deskMarqueeA     [2]float32
	deskMarqueeB     [2]float32
	deskRenamePath   string
	deskRenameName   string
	deskDragIconPath string
	deskClip         []api.FileInfo
	deskClipCut      bool
	deskThumbs       map[string]*ui.Bitmap
	deskThumbing     map[string]bool
	deskThumbN       int

	deskWidgets       []*deskWidget
	deskWidgetsInited bool

	netAt      time.Time
	netRx      float64
	netTx      float64
	netRxRate  float64
	netTxRate  float64

	// preview / editor
	editorOpen  bool
	editorNode  string
	editorPath  string
	editorTitle string
	editorText  string
	editorDirty bool
	editorErr   string

	previewImage *ui.Bitmap
	previewNode  string
	previewPath  string
	previewKind  string // "image", "text", "other"
	previewText  string
	previewErr   string

	// sidebar / storage
	sidebar []*api.SidebarItem
	nodes   []api.StorageNode
	// expanded state for sidebar sections
	sidebarOpen bool

	// dashboard
	overview map[string]any
	overviewAt time.Time
	tasks    []api.Task
	processes []processInfo

	// docker
	dockerOK     bool
	containers   []api.Container
	images       []api.Image
	compose      []api.ComposeProject
	networks     []api.Network
	volumes      []api.Volume
	dockerTab    int
	dockerLogs   string
	dockerLogsID string
	dockerLogsTitle string

	// chat
	chatMessages []chatMsg
	chatDraft    string
	chatStream   bool
	chatThinking string
	chatConvID   string
	chatConvs    []api.Conversation
	chatErr      string
	chatList     ui.ListState
	chatMD       markdownOptions

	// terminal
	term *terminalHandle

	// embedded web UI
	web *webHandle

	// toasts
	toast    toastState
	confirm  confirmState

	// the launcher: the Launchpad and Spotlight
	launch launcherState

	// the desktop's windows as they were left, kept between launches
	deskSig    string    // the layout seen last
	deskSaved  string    // the layout written last
	deskStable time.Time // when the layout last changed

	// qaMode marks a run of the development driver, which wants a clean
	// desktop and must not write over the user's own.
	qaMode bool

	// share link dialog, and offline download dialog
	shareOpen   bool
	shareNode   string
	sharePath   string
	shareName   string
	shareURL    string
	shareExpiry int // index into shareExpiries
	shareBusy   bool
	shareErr    string

	offlineOpen  bool
	offlineNode  string
	offlineDir   string
	offlineURLs  string
	offlineBusy  bool
	offlineErr   string

	// theme
	dark bool

	mu sync.Mutex
}

type phase int

const (
	phaseLogin phase = iota
	phaseConnecting
	phaseReady
)

type chatMsg struct {
	Role     string
	Content  string
	Thinking string
	Streaming bool
	Err      bool
}

type conversation struct {
	ID        string `json:"ID"`
	Title     string `json:"Title"`
	UpdatedAt int64  `json:"UpdatedAt"`
}

type processInfo struct {
	PID     int     `json:"pid"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Mem     float64 `json:"mem"`
	Command string  `json:"command"`
}

type toastState struct {
	Message string
	Kind    string // "info", "error", "success"
	At      time.Time
}

type confirmState struct {
	Open    bool
	Title   string
	Message string
	Action  func()
}

// loginHTTP posts the password to the backend and returns the JWT.
func loginHTTP(serverURL, password string) (string, error) {
	body, _ := json.Marshal(map[string]string{"password": password})
	req, err := http.NewRequest("POST", strings.TrimRight(serverURL, "/")+"/api/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("unexpected response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != 200 || out.Data.Token == "" {
		msg := out.Message
		if msg == "" {
			msg = fmt.Sprintf("login failed (HTTP %d)", resp.StatusCode)
		}
		return "", fmt.Errorf("%s", msg)
	}
	return out.Data.Token, nil
}

// setupHTTP sets the initial password when the server has none.
func setupHTTP(serverURL, password string) (string, error) {
	body, _ := json.Marshal(map[string]string{"password": password})
	req, err := http.NewRequest("POST", strings.TrimRight(serverURL, "/")+"/api/setup-password", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("unexpected response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != 200 || out.Data.Token == "" {
		msg := out.Message
		if msg == "" {
			msg = fmt.Sprintf("setup failed (HTTP %d)", resp.StatusCode)
		}
		return "", fmt.Errorf("%s", msg)
	}
	return out.Data.Token, nil
}

// authStatus asks whether the server still needs its first password.
func authStatus(serverURL string) (needSetup bool, err error) {
	hc := &http.Client{Timeout: 10 * time.Second}
	resp, err := hc.Get(strings.TrimRight(serverURL, "/") + "/api/auth/status")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	var out struct {
		Data struct {
			NeedSetup bool `json:"needSetup"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return false, err
	}
	return out.Data.NeedSetup, nil
}
