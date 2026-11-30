package main

import (
	"encoding/json"
	"strings"
	"time"

	"webos-native/internal/api"
	"webos-native/internal/rpc"
)

// onSectionEnter runs when the user switches to a section.
func (a *app) onSectionEnter() {
	switch a.section {
	case "dashboard":
		a.refreshOverview()
	case "files":
		t := a.fmActive()
		if len(t.Files) == 0 {
			a.fmReload(false)
		}
		a.fmWatch()
		a.fmLoadTrashCount()
		a.refreshSidebar()
	case "docker":
		a.refreshDocker()
	case "chat":
		a.loadConversations()
	case "tasks":
		a.loadTasks()
	}
}

// startSession connects the socket, subscribes to the push channels, and
// loads the first data.
func (a *app) startSession() {
	if a.client != nil {
		a.client.Close()
	}
	client := rpc.New(a.serverURL, a.token)
	a.client = client
	a.api = api.New(client)
	client.OnState = func(st rpc.State) {
		a.win.Update(func() {
			if st.Authorized {
				a.username = st.Username
				if a.phase == phaseConnecting {
					a.phase = phaseReady
					a.enterDesktop()
				}
			}
		})
	}
	client.OnNotification = func(method string, params json.RawMessage) {
		a.onNotification(method, params)
	}
	client.Connect()

	// subscriptions
	client.Subscribe("sub.overview", 2*time.Second)
	client.Subscribe("sub.tasks", 2*time.Second)
	client.Subscribe("sub.docker_containers", 2*time.Second)
	client.Subscribe("sub.docker_images", 5*time.Second)
	client.Subscribe("sub.docker_compose", 5*time.Second)
	client.Subscribe("sub.docker_networks", 5*time.Second)
	client.Subscribe("sub.docker_volumes", 5*time.Second)
	client.Subscribe("sub.storage_nodes", 0)
	client.Subscribe("sub.sidebar", 0)

	a.phase = phaseConnecting
	a.loadConversations()
}

// onNotification routes server pushes into the app state.
func (a *app) onNotification(method string, params json.RawMessage) {
	switch method {
	case "chat.delta", "chat.thinking", "chat.done", "chat.error":
		a.handleChatNotification(method, params)
		return
	case "terminal.output", "terminal.exited":
		a.handleTerminalNotification(method, params)
		return
	case "system.notify":
		var n struct {
			Level   string `json:"level"`
			Title   string `json:"title"`
			Message string `json:"message"`
			Source  string `json:"source"`
		}
		_ = json.Unmarshal(params, &n)
		kind := "info"
		if n.Level == "error" {
			kind = "error"
		} else if n.Level == "success" {
			kind = "success"
		}
		msg := n.Title
		if n.Message != "" {
			if msg != "" {
				msg += ": "
			}
			msg += n.Message
		}
		if msg != "" {
			a.notify(msg, kind)
		}
		return
	}

	switch method {
	case "sub.overview":
		var ov map[string]any
		if json.Unmarshal(params, &ov) == nil {
			a.win.Update(func() {
				a.overview = ov
				a.overviewAt = time.Now()
			})
		}
	case "sub.tasks":
		var out struct {
			Tasks []api.Task `json:"tasks"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() { a.tasks = out.Tasks })
		}
	case "sub.docker_containers":
		var out struct {
			Available  bool            `json:"available"`
			Containers []api.Container `json:"containers"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() {
				a.dockerOK = out.Available
				a.containers = out.Containers
			})
		}
	case "sub.docker_images":
		var out struct {
			Available bool        `json:"available"`
			Images    []api.Image `json:"images"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() { a.images = out.Images })
		}
	case "sub.docker_compose":
		var out struct {
			Available bool                 `json:"available"`
			Projects  []api.ComposeProject `json:"projects"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() { a.compose = out.Projects })
		}
	case "sub.docker_networks":
		var out struct {
			Available bool          `json:"available"`
			Networks  []api.Network `json:"networks"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() { a.networks = out.Networks })
		}
	case "sub.docker_volumes":
		var out struct {
			Available bool         `json:"available"`
			Volumes   []api.Volume `json:"volumes"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() { a.volumes = out.Volumes })
		}
	case "sub.storage_nodes":
		var nodes []api.StorageNode
		if json.Unmarshal(params, &nodes) == nil {
			a.win.Update(func() {
				a.nodes = nodes
				if a.nodeID == "" && len(nodes) > 0 {
					a.nodeID = nodes[0].ID
					a.fmActive()
					a.fmReload(false)
				}
			})
		}
	case "sub.sidebar":
		var items []*api.SidebarItem
		if json.Unmarshal(params, &items) == nil {
			a.win.Update(func() { a.sidebar = items })
		}
	case "fs.watch":
		// A folder in view changed: the server sends its listing whole.
		var out struct {
			NodeID string         `json:"nodeId"`
			Path   string         `json:"path"`
			Files  []api.FileInfo `json:"files"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() {
				a.deskApplyWatch(out.NodeID, out.Path, out.Files)
				a.fmApplyWatch(out.NodeID, out.Path, out.Files)
			})
		}
	case "fs.stat_size":
		var out struct {
			NodeID    string `json:"nodeId"`
			Path      string `json:"path"`
			Size      int64  `json:"size"`
			ItemCount int    `json:"itemCount"`
		}
		if json.Unmarshal(params, &out) == nil {
			a.win.Update(func() {
				a.fmState().Sizes[out.Path] = api.DirSize{Size: out.Size, Count: out.ItemCount}
			})
		}
	case "fs.trash_changed":
		a.win.Update(func() {
			if a.fmState().Trash {
				a.fmLoadTrash()
			}
			a.fmLoadTrashCount()
		})
	case "fs.error":
		var out struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(params, &out) == nil && out.Message != "" {
			a.notify(out.Message, "error")
		}
	}
}

// fmApplyWatch shows a folder's new listing, when a tab shows that folder.
func (a *app) fmApplyWatch(node, p string, files []api.FileInfo) {
	for _, t := range a.fmState().Tabs {
		if t.Node != node || t.Cwd != p {
			continue
		}
		// Keep what the user chose, and drop what is gone.
		t.Files = files
		a.fmPrune(t)
		if len(files) == 0 {
			t.More, t.Cursor = false, ""
		}
	}
}

func (a *app) refreshOverview() {
	// sub.overview pushes every two seconds once subscribed; a fresh
	// subscription delivers it at once, so nothing else is needed here.
}

func (a *app) refreshSidebar() {
	// The sidebar arrives through sub.sidebar; nothing else to fetch.
}

func (a *app) refreshDocker() {
	a.loadDocker()
}

func (a *app) loadTasks() {
	go func() {
		var tasks []api.Task
		if err := a.client.Call("task.list", nil, &tasks); err != nil {
			return
		}
		a.win.Update(func() { a.tasks = tasks })
	}()
}

func (a *app) cancelTask(id string) {
	go func() {
		_ = a.client.Notify("task.cancel", map[string]any{"data": id})
	}()
}

// doLogin validates the form, gets a JWT, and starts the session.
func (a *app) doLogin() {
	if a.busy {
		return
	}
	server := strings.TrimSpace(a.serverURL)
	if server == "" {
		a.loginErr = "Enter the server address."
		return
	}
	if !strings.HasPrefix(server, "http://") && !strings.HasPrefix(server, "https://") {
		server = "http://" + server
		a.serverURL = server
	}
	server = strings.TrimRight(server, "/")

	if a.needSetup {
		if len(a.setupPwd) < 8 {
			a.loginErr = "The password must be at least 8 characters."
			return
		}
		if a.setupPwd != a.setupConfirm {
			a.loginErr = "The two passwords do not match."
			return
		}
	}

	a.busy = true
	a.loginErr = ""
	pwd := a.loginPwd
	if a.needSetup {
		pwd = a.setupPwd
	}
	needSetup := a.needSetup
	go func() {
		var token string
		var err error
		if needSetup {
			token, err = setupHTTP(server, pwd)
		} else {
			token, err = loginHTTP(server, pwd)
		}
		a.win.Update(func() {
			a.busy = false
			if err != nil {
				a.loginErr = err.Error()
				return
			}
			a.serverURL = server
			a.token = token
			a.loginPwd = ""
			a.setupPwd = ""
			a.setupConfirm = ""
			a.store.Update(func(pd *persisted) {
				pd.ServerURL = server
				pd.Token = token
			})
			a.startSession()
		})
	}()
}

// tryRestore reconnects with the stored token when the app starts.
func (a *app) tryRestore() {
	pd := a.store.Get()
	if pd.ServerURL != "" {
		a.serverURL = pd.ServerURL
	}
	if pd.Theme == "dark" {
		a.dark = true
	}
	if pd.Token != "" && pd.ServerURL != "" {
		a.token = pd.Token
		a.phase = phaseConnecting
		a.startSession()
		return
	}
	a.detectSetup()
}

func (a *app) detectSetup() {
	server := strings.TrimSpace(a.serverURL)
	if server == "" {
		return
	}
	if !strings.HasPrefix(server, "http://") && !strings.HasPrefix(server, "https://") {
		server = "http://" + server
	}
	go func() {
		need, err := authStatus(strings.TrimRight(server, "/"))
		if err != nil {
			return
		}
		a.win.Update(func() { a.needSetup = need })
	}()
}

func (a *app) logout() {
	a.fmUnwatchAll()
	if a.client != nil {
		a.client.Close()
		a.client = nil
	}
	a.api = nil
	a.token = ""
	a.phase = phaseLogin
	a.username = ""
	a.files = nil
	a.chatMessages = nil
	a.chatConvs = nil
	a.containers = nil
	a.tasks = nil
	a.dockerLogsID = ""
	a.store.Update(func(pd *persisted) { pd.Token = "" })
	a.detectSetup()
}

func (a *app) toggleTheme() {
	a.dark = !a.dark
	a.store.Update(func(pd *persisted) {
		if a.dark {
			pd.Theme = "dark"
		} else {
			pd.Theme = "light"
		}
	})
}

