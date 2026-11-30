package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"webos-native/internal/icons"
)

// winHandle wraps the main window so app code can update it from goroutines.
type winHandle struct {
	mu sync.Mutex
	w  *mygo.Window
}

func (h *winHandle) Set(w *mygo.Window) {
	h.mu.Lock()
	h.w = w
	h.mu.Unlock()
}

func (h *winHandle) Window() *mygo.Window {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.w
}

// Update runs fn on the main thread and redraws.
func (h *winHandle) Update(fn func()) {
	if w := h.Window(); w != nil {
		w.Update(fn)
		return
	}
	fn()
}

// ---------- terminal ----------

// terminalConn adapts the backend's pty session to the terminal plugin.
type terminalConn struct {
	a      *app
	sid    string
	mu     sync.Mutex
	ch     chan []byte
	buf    []byte
	done   chan struct{}
	end    chan struct{}
	once   sync.Once
	endOne sync.Once
	close  func()
}

func newTerminalConn(a *app, sid string) *terminalConn {
	return &terminalConn{
		a:    a,
		sid:  sid,
		ch:   make(chan []byte, 256),
		done: make(chan struct{}),
		end:  make(chan struct{}),
	}
}

func (t *terminalConn) Write(p []byte) (int, error) {
	select {
	case <-t.done:
		return 0, os.ErrClosed
	case <-t.end:
		return 0, os.ErrClosed
	default:
	}
	if err := t.a.client.Notify("terminal.input", map[string]any{"sid": t.sid, "data": string(p)}); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t *terminalConn) Read(p []byte) (int, error) {
	for {
		if len(t.buf) > 0 {
			n := copy(p, t.buf)
			t.buf = t.buf[n:]
			return n, nil
		}
		select {
		case data := <-t.ch:
			t.buf = data
		case <-t.end:
			// Drain what the server sent before it hung up.
			select {
			case data := <-t.ch:
				t.buf = data
				continue
			default:
			}
			return 0, os.ErrClosed
		case <-t.done:
			return 0, os.ErrClosed
		}
	}
}

func (t *terminalConn) Resize(cols, rows int) error {
	return t.a.client.Notify("terminal.resize", map[string]any{"sid": t.sid, "cols": cols, "rows": rows})
}

func (t *terminalConn) push(data string) {
	select {
	case <-t.done:
		return
	case <-t.end:
		return
	default:
	}
	select {
	case t.ch <- []byte(data):
	default:
	}
}

// finish marks the remote end as gone, so the plugin's reader stops.
func (t *terminalConn) finish() {
	t.endOne.Do(func() { close(t.end) })
}

func (t *terminalConn) Close() error {
	t.once.Do(func() {
		close(t.done)
		t.finish()
		_ = t.a.client.Notify("terminal.close", map[string]any{"sid": t.sid})
	})
	return nil
}

// terminalHandle is the terminal session shown in the Terminal section.
type terminalHandle struct {
	mu      sync.Mutex
	term    *terminal.Terminal
	conn    *terminalConn
	sid     string
	err     string
	busy    bool
	pending map[string][]string // output that arrived before the conn existed
}

func (a *app) ensureTerminal() {
	if a.term == nil {
		a.term = &terminalHandle{}
	}
	a.term.mu.Lock()
	if a.term.term != nil || a.term.busy {
		a.term.mu.Unlock()
		return
	}
	a.term.busy = true
	a.term.mu.Unlock()

	go func() {
		sid, err := a.openTerminalSession()
		if err != nil {
			a.term.mu.Lock()
			a.term.err = err.Error()
			a.term.busy = false
			a.term.mu.Unlock()
			a.win.Update(func() {})
			return
		}
		conn := newTerminalConn(a, sid)
		a.term.mu.Lock()
		// Output may have arrived between the reply and now.
		if pending := a.term.pending[sid]; len(pending) > 0 {
			for _, chunk := range pending {
				conn.push(chunk)
			}
			delete(a.term.pending, sid)
		}
		a.term.conn = conn
		a.term.sid = sid
		a.term.mu.Unlock()
		term, err := terminal.New(terminal.Options{
			Conn:    conn,
			OnTitle: func(title string) {},
			OnExit:  func(int) { a.win.Update(func() {}) },
		})
		a.term.mu.Lock()
		a.term.term = term
		a.term.err = ""
		a.term.busy = false
		if err != nil {
			a.term.err = err.Error()
			a.term.term = nil
		}
		a.term.mu.Unlock()
		a.win.Update(func() {})
	}()
}

// handleTerminalNotification routes the pty's output and exit pushes to the
// live connection. It runs on the socket's read goroutine, so it never blocks.
func (a *app) handleTerminalNotification(method string, params json.RawMessage) {
	var n struct {
		Sid  string `json:"sid"`
		Data string `json:"data"`
	}
	_ = json.Unmarshal(params, &n)
	if n.Sid == "" {
		return
	}
	if a.term == nil {
		return
	}
	a.term.mu.Lock()
	conn := a.term.conn
	if conn != nil && conn.sid != n.Sid {
		conn = nil
	}
	if method == "terminal.output" && conn == nil {
		if a.term.pending == nil {
			a.term.pending = map[string][]string{}
		}
		// Keep at most a screenful or two of early output.
		if len(a.term.pending[n.Sid]) < 64 {
			a.term.pending[n.Sid] = append(a.term.pending[n.Sid], n.Data)
		}
	}
	a.term.mu.Unlock()

	if conn == nil {
		return
	}
	switch method {
	case "terminal.output":
		conn.push(n.Data)
	case "terminal.exited":
		conn.finish()
		a.win.Update(func() {})
	}
}

func (a *app) openTerminalSession() (string, error) {
	var out struct {
		Sid string `json:"sid"`
	}
	if err := a.client.Call("terminal.open", nil, &out); err != nil {
		return "", err
	}
	return out.Sid, nil
}

func (a *app) viewTerminal(c *ui.Context, p palette) {
	t := p.T
	a.ensureTerminal()

	a.term.mu.Lock()
	term := a.term.term
	errMsg := a.term.err
	busy := a.term.busy
	a.term.mu.Unlock()

	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(8, 14).Gap(8).AlignItems(ui.Center).Background(p.Card).
			BorderWidth(0, 0, 1, 0).BorderColor(p.SidebarLine).Children(func() {
			ui.Icon(c, icons.Get("terminal")).FontSize(14).TextColor(t.TextMuted)
			ui.Text(c, "Shell on the server").FontSize(12).Bold().Grow(1)
			ui.Text(c, "Runs the login shell of the server user").FontSize(11).TextColor(t.TextMuted)
			if ui.Button(c, "").Label("Restart").Tooltip("Restart the shell").Children(func() {
				ui.Icon(c, icons.Get("rotate-cw"))
			}).Clicked() {
				a.restartTerminal()
			}
		})
		if errMsg != "" {
			ui.Column(c).Fill().Center().Gap(10).Children(func() {
				ui.Icon(c, icons.Get("circle-alert")).Size(28, 28).TextColor(t.Danger)
				ui.Text(c, "The terminal is unavailable").FontSize(14).Bold()
				ui.Text(c, errMsg).FontSize(12).TextColor(t.TextMuted).MaxWidth(420).TextAlign(ui.Center)
				ui.Button(c, "Try again").OnClick(func() { a.restartTerminal() })
			})
			return
		}
		if term == nil {
			ui.Column(c).Fill().Center().Gap(10).Children(func() {
				ui.Spinner(c).Size(22, 22).TextColor(t.Accent)
				ui.Text(c, "Starting a shell…").FontSize(12).TextColor(t.TextMuted)
				_ = busy
			})
			return
		}
		ui.Box(c).Grow(1).Padding(8).Background(termBg(a.dark)).Children(func() {
			terminal.View(c, term).Fill().AutoFocus()
		})
	})
}

func (a *app) restartTerminal() {
	if a.term == nil {
		a.term = &terminalHandle{}
		return
	}
	a.term.mu.Lock()
	old := a.term.conn
	if a.term.term != nil {
		a.term.term.Close()
	}
	a.term.term = nil
	a.term.conn = nil
	a.term.sid = ""
	a.term.err = ""
	a.term.busy = false
	a.term.pending = nil
	a.term.mu.Unlock()
	if old != nil {
		old.Close()
	}
	a.ensureTerminal()
}

// ---------- embedded web UI ----------

// webHandle owns the embedded web view of the server's own UI.
type webHandle struct {
	mu    sync.Mutex
	wv    *mygo.WebView
	token string // the token the web view's page was seeded with
	url   string
}

// ensureWebView creates the embedded web view of the server's web UI. The
// page's own sign-in is skipped by seeding its token in localStorage before
// any of its scripts run.
func (a *app) ensureWebView() {
	if !mygo.WebViewAvailable() {
		return
	}
	base := strings.TrimRight(a.serverURL, "/")
	a.web.mu.Lock()
	if a.web.wv != nil {
		stale := a.web.token != a.token || a.web.url != base
		if !stale {
			a.web.mu.Unlock()
			return
		}
		old := a.web.wv
		a.web.wv = nil
		a.web.mu.Unlock()
		old.Destroy()
	} else {
		a.web.mu.Unlock()
	}

	win := a.win.Window()
	if win == nil {
		return
	}
	seed := ""
	if a.token != "" {
		seed = "try{localStorage.setItem('fm_token'," + strconv.Quote(a.token) + ")}catch(e){}"
	}
	wv, err := win.NewWebView(mygo.WebViewOptions{
		URL:             base + "/",
		BackgroundColor: "#ffffff",
		Page: mygo.PageOptions{
			PreloadScript: seed,
		},
	})
	if err != nil {
		return
	}
	a.web.mu.Lock()
	a.web.wv = wv
	a.web.token = a.token
	a.web.url = base
	a.web.mu.Unlock()
	a.win.Update(func() {})
}

func (a *app) viewWeb(c *ui.Context, p palette) {
	t := p.T
	a.ensureWebView()
	a.web.mu.Lock()
	wv := a.web.wv
	a.web.mu.Unlock()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(8, 14).Gap(8).AlignItems(ui.Center).Background(p.Card).
			BorderWidth(0, 0, 1, 0).BorderColor(p.SidebarLine).Children(func() {
			ui.Icon(c, icons.Get("globe")).FontSize(14).TextColor(t.TextMuted)
			ui.Text(c, "The server's web desktop").FontSize(12).Bold().Grow(1)
			ui.Text(c, "Every app of the web UI, embedded").FontSize(11).TextColor(t.TextMuted)
			if ui.Button(c, "Reload").Clicked() && wv != nil {
				wv.Page().Reload()
			}
			if ui.Button(c, "Open in browser").Clicked() {
				openExternal(strings.TrimRight(a.serverURL, "/") + "/")
			}
		})
		if wv == nil {
			ui.Column(c).Fill().Center().Gap(8).Children(func() {
				ui.Text(c, "The embedded web view is not available here.").FontSize(12).TextColor(t.TextMuted)
				ui.Button(c, "Open in browser").OnClick(func() { openExternal(strings.TrimRight(a.serverURL, "/") + "/") })
			})
			return
		}
		ui.WebView(c, wv).Grow(1)
	})
}

func openExternal(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}

func termBg(dark bool) ui.Color {
	if dark {
		return ui.Hex("#0c0c0f")
	}
	return ui.Hex("#fbfbfc")
}

