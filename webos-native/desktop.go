package main

import (
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
)

// The desktop shell: a wallpaper, a menu bar at the top, a dock at the
// bottom, and windows the user moves, resizes, stacks and snaps, as an
// operating system's own. Every app runs in one or more of these windows;
// the apps themselves are the views in view_*.go.

const (
	topBarH   float32 = 30
	dockH     float32 = 84
	winTitleH float32 = 38
	edgeGrab  float32 = 6
	minWinW   float32 = 420
	minWinH   float32 = 260
)

// appDef describes one app of the desktop, as the web UI's manifests do.
type appDef struct {
	ID       string
	Name     string
	Icon     string
	From, To ui.Color // the tile's gradient
	W, H     float32  // the default window size
	MinW     float32
	MinH     float32
	Single   bool // one window at a time
	InDock   bool
	Order    int
}

// appDefs are the apps the desktop offers, in dock order.
var appDefs = []*appDef{
	{ID: "files", Name: "Files", Icon: "folder", From: ui.Hex("#60a5fa"), To: ui.Hex("#2563eb"),
		W: 960, H: 620, MinW: 620, MinH: 380, InDock: true, Order: 1},
	{ID: "terminal", Name: "Terminal", Icon: "terminal", From: ui.Hex("#4b5563"), To: ui.Hex("#111827"),
		W: 780, H: 480, MinW: 420, MinH: 240, Single: true, InDock: true, Order: 2},
	{ID: "docker", Name: "Containers", Icon: "container", From: ui.Hex("#38bdf8"), To: ui.Hex("#1d4ed8"),
		W: 980, H: 620, MinW: 640, MinH: 400, Single: true, InDock: true, Order: 3},
	{ID: "chat", Name: "Assistant", Icon: "sparkles", From: ui.Hex("#c084fc"), To: ui.Hex("#7c3aed"),
		W: 860, H: 640, MinW: 560, MinH: 420, Single: true, InDock: true, Order: 4},
	{ID: "tasks", Name: "Activity", Icon: "activity", From: ui.Hex("#fb923c"), To: ui.Hex("#dc2626"),
		W: 720, H: 540, MinW: 460, MinH: 320, Single: true, InDock: true, Order: 5},
	{ID: "system", Name: "System", Icon: "gauge", From: ui.Hex("#34d399"), To: ui.Hex("#0f766e"),
		W: 880, H: 640, MinW: 560, MinH: 380, Single: true, InDock: true, Order: 6},
	{ID: "settings", Name: "Settings", Icon: "settings", From: ui.Hex("#94a3b8"), To: ui.Hex("#475569"),
		W: 760, H: 560, MinW: 520, MinH: 360, Single: true, InDock: true, Order: 7},
	{ID: "web", Name: "Web desktop", Icon: "globe", From: ui.Hex("#a3e635"), To: ui.Hex("#15803d"),
		W: 1100, H: 720, MinW: 640, MinH: 420, Single: true, InDock: true, Order: 8},
}

func appDefOf(id string) *appDef {
	for _, d := range appDefs {
		if d.ID == id {
			return d
		}
	}
	return appDefs[0]
}

// winInst is one window of the desktop.
type winInst struct {
	ID  uint64
	App string

	X, Y, W, H float32
	Prev       ui.Rect // before maximizing or snapping
	Max        bool
	Min        bool
	Z          int

	// fm is the file manager's own state when App is "files": every file
	// window browses on its own.
	fm *fmState
}

// desktop is the window manager's state.
type desktop struct {
	wins  []*winInst
	seq   uint64
	z     int
	focus uint64

	cascade int   // where the next window opens
	snap    string // "left", "right", "full" while a drag nears an edge
}

// deskInit makes the desktop, once.
func (a *app) deskInit() {
	if a.desk != nil {
		return
	}
	a.desk = &desktop{z: 10}
}

// deskActive returns the window with the focus, or the topmost one.
func (a *app) deskActive() *winInst {
	d := a.desk
	if d == nil {
		return nil
	}
	for _, w := range d.wins {
		if w.ID == d.focus && !w.Min {
			return w
		}
	}
	var top *winInst
	for _, w := range d.wins {
		if w.Min {
			continue
		}
		if top == nil || w.Z > top.Z {
			top = w
		}
	}
	return top
}

func (a *app) deskByID(id uint64) *winInst {
	if a.desk == nil {
		return nil
	}
	for _, w := range a.desk.wins {
		if w.ID == id {
			return w
		}
	}
	return nil
}

// deskArea returns the room windows live in: the window less the menu bar,
// in the window's own coordinates.
func (a *app) deskArea(c *ui.Context) (w, h float32) {
	w, h = c.Size()
	return w, h - topBarH
}

// deskFocus raises a window and gives it the keyboard focus.
func (a *app) deskFocus(w *winInst) {
	if w == nil || a.desk == nil {
		return
	}
	a.desk.z++
	w.Z = a.desk.z
	w.Min = false
	a.desk.focus = w.ID
	a.section = w.App
	// The desktop's keys go with the desktop, not with a window.
	a.deskOwnsKeys = false
	if w.fm != nil {
		a.nodeID, a.cwd = a.fmTabPlace(w.fm)
	}
}

// deskOpen opens an app's window, or focuses its window when it is a
// singleton that is already open.
func (a *app) deskOpen(id string) *winInst {
	a.deskInit()
	def := appDefOf(id)
	if def.Single {
		for _, w := range a.desk.wins {
			if w.App == id {
				a.deskFocus(w)
				return w
			}
		}
	}
	cw, ch := a.desktopSize()
	w := &winInst{ID: a.desk.seq + 1, App: id}
	a.desk.seq++
	w.W, w.H = def.W, def.H
	if w.W > cw-40 {
		w.W = cw - 40
	}
	if w.H > ch-topBarH-dockH-20 {
		w.H = ch - topBarH - dockH - 20
	}
	if w.W < def.MinW {
		w.W = def.MinW
	}
	if w.H < def.MinH {
		w.H = def.MinH
	}
	w.X, w.Y = a.deskCascade(w.W, w.H)
	if id == "files" {
		w.fm = &fmState{}
		a.fmInitFor(w.fm)
	}
	a.desk.wins = append(a.desk.wins, w)
	a.deskFocus(w)
	if w.fm != nil {
		a.curFM = w.fm
		t := a.fmActive()
		a.curFM = nil
		if len(t.Files) == 0 {
			a.fmReload(false)
		}
		a.fmWatch()
	}
	a.onAppOpen(id)
	return w
}

// desktopSize is the size of the main window's content, as the last frame
// laid it out.
func (a *app) desktopSize() (w, h float32) {
	if a.lastW > 0 && a.lastH > 0 {
		return a.lastW, a.lastH
	}
	if a.win.Window() != nil {
		if bw, bh := a.win.Window().ContentSize(); bw > 0 && bh > 0 {
			return float32(bw), float32(bh)
		}
	}
	return 1240, 820
}

// deskCascade picks where a new window opens: a little below and right of
// the last one, wrapped to fit.
func (a *app) deskCascade(w, h float32) (x, y float32) {
	cw, ch := a.desktopSize()
	ch -= topBarH
	step := float32(28)
	n := a.desk.cascade
	a.desk.cascade = (a.desk.cascade + 1) % 7
	x = 40 + step*float32(n)
	y = 30 + step*float32(n)
	if x+w > cw-20 {
		x = max(10, cw-w-40)
	}
	if y+h > ch-dockH-10 {
		y = max(10, ch-dockH-h-10)
	}
	return x, y
}

// deskClose closes a window.
func (a *app) deskClose(w *winInst) {
	if w == nil || a.desk == nil {
		return
	}
	for i, x := range a.desk.wins {
		if x == w {
			a.desk.wins = append(a.desk.wins[:i], a.desk.wins[i+1:]...)
			break
		}
	}
	if a.desk.focus == w.ID {
		a.desk.focus = 0
		if next := a.deskActive(); next != nil {
			a.deskFocus(next)
		}
	}
	if w.fm != nil && a.api != nil {
		for key := range w.fm.watched {
			if node, path, ok := strings.Cut(key, ":"); ok {
				_ = a.api.Unwatch(node, path)
			}
		}
	}
}

// deskMinimize hides a window, keeping it in the dock.
func (a *app) deskMinimize(w *winInst) {
	if w == nil {
		return
	}
	w.Min = true
	if a.desk.focus == w.ID {
		a.desk.focus = 0
	}
}

// deskToggleMax zooms a window to the desktop, or back.
func (a *app) deskToggleMax(w *winInst) {
	if w == nil {
		return
	}
	cw, ch := a.desktopSize()
	if w.Max {
		w.X, w.Y, w.W, w.H = w.Prev.X, w.Prev.Y, w.Prev.W, w.Prev.H
		w.Max = false
		return
	}
	w.Prev = ui.Rect{X: w.X, Y: w.Y, W: w.W, H: w.H}
	w.Max = true
	a.deskFit(w, cw, ch)
}

// deskFit fills the room above the dock with a maximized window.
func (a *app) deskFit(w *winInst, cw, ch float32) {
	w.X, w.Y = 0, 0
	w.W = cw
	w.H = ch - topBarH - dockH + 6
}

// deskSnap moves a window into a half or the whole of the desktop.
func (a *app) deskSnap(w *winInst, zone string) {
	cw, ch := a.desktopSize()
	usableH := ch - topBarH - dockH + 6
	if !w.Max {
		w.Prev = ui.Rect{X: w.X, Y: w.Y, W: w.W, H: w.H}
	}
	switch zone {
	case "left":
		w.X, w.Y, w.W, w.H = 4, 0, cw/2-8, usableH
	case "right":
		w.X, w.Y, w.W, w.H = cw/2+4, 0, cw/2-8, usableH
	case "full":
		w.X, w.Y, w.W, w.H = 0, 0, cw, usableH
		w.Max = true
	default:
		return
	}
}

// snapZone says which edge the pointer is near, if any.
func snapZone(x, y, w, h float32) string {
	switch {
	case x <= 12:
		return "left"
	case x >= w-12:
		return "right"
	case y <= 6:
		return "full"
	}
	return ""
}

// winAppWindows returns the windows of an app, topmost first.
func (a *app) winAppWindows(id string) []*winInst {
	var out []*winInst
	if a.desk == nil {
		return nil
	}
	for _, w := range a.desk.wins {
		if w.App == id {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Z > out[j].Z })
	return out
}

// dockActivate is what a press on a dock icon does, as the web UI's dock:
// it brings the app's window forward, brings a minimized one back, or
// opens the app.
func (a *app) dockActivate(id string) {
	wins := a.winAppWindows(id)
	if len(wins) == 0 {
		a.deskOpen(id)
		return
	}
	active := a.deskActive()
	top := wins[0]
	hidden := true
	for _, w := range wins {
		if !w.Min {
			hidden = false
		}
	}
	if top.Min || hidden {
		a.deskFocus(top)
		return
	}
	if active != nil && active.ID == top.ID {
		a.deskMinimize(top)
		return
	}
	a.deskFocus(top)
}

// onAppOpen runs when a window of an app opens.
func (a *app) onAppOpen(id string) {
	switch id {
	case "system":
		a.refreshOverview()
	case "docker":
		a.refreshDocker()
	case "chat":
		a.loadConversations()
	case "tasks":
		a.loadTasks()
	case "files":
		a.fmLoadTrashCount()
		a.refreshSidebar()
	}
}

// fmTabPlace is where a file manager's active tab is.
func (a *app) fmTabPlace(f *fmState) (node, path string) {
	if f == nil || len(f.Tabs) == 0 {
		return a.nodeID, a.cwd
	}
	t := f.Tabs[min(f.At, len(f.Tabs)-1)]
	return t.Node, t.Cwd
}

// forEachFM runs fn for each file manager's state.
func (a *app) forEachFM(fn func(f *fmState)) {
	if a.desk == nil {
		return
	}
	for _, w := range a.desk.wins {
		if w.fm != nil {
			fn(w.fm)
		}
	}
}

// fmState returns the file manager state the caller acts on: the window
// being drawn, the focused window's, or the first file window's.
func (a *app) fmState() *fmState {
	if a.curFM != nil {
		return a.curFM
	}
	if w := a.deskActive(); w != nil && w.fm != nil {
		return w.fm
	}
	if a.desk != nil {
		for _, w := range a.desk.wins {
			if w.fm != nil {
				return w.fm
			}
		}
	}
	if a.looseFM == nil {
		a.looseFM = &fmState{}
		a.fmInitFor(a.looseFM)
	}
	return a.looseFM
}

// fmInitFor reads the saved view into a file manager's state.
func (a *app) fmInitFor(f *fmState) {
	if f.inited {
		return
	}
	f.inited = true
	pd := a.store.Get()
	f.Grid = pd.FMGrid
	f.Details = pd.FMDetails == nil || *pd.FMDetails
	f.Rail = true
	f.Sort = ui.SortOrder{Column: pd.FMSort, Descending: pd.FMSortDesc}
	if f.Sort.Column == "" {
		f.Sort = ui.SortOrder{Column: "name"}
	}
	f.Sizes = map[string]api.DirSize{}
	f.watched = map[string]bool{}
	f.thumbs = map[string]*ui.Bitmap{}
	f.thumbing = map[string]bool{}
}

// wallColors resolves the wallpaper preference into the two colors of its
// gradient, or the default one the web UI shows.
func wallColors(pref string) (ui.Color, ui.Color, string) {
	name := strings.TrimPrefix(pref, "gradient:")
	switch name {
	case "from-blue-200 via-cyan-200 to-teal-200":
		return ui.Hex("#bfdbfe"), ui.Hex("#99f6e4"), ""
	case "from-purple-200 via-pink-200 to-red-200":
		return ui.Hex("#e9d5ff"), ui.Hex("#fecaca"), ""
	case "from-green-200 via-emerald-200 to-teal-200":
		return ui.Hex("#bbf7d0"), ui.Hex("#99f6e4"), ""
	case "from-orange-200 via-amber-200 to-yellow-200":
		return ui.Hex("#fed7aa"), ui.Hex("#fef08a"), ""
	case "from-slate-700 via-slate-800 to-slate-900":
		return ui.Hex("#334155"), ui.Hex("#0f172a"), ""
	case "from-indigo-500 via-purple-500 to-pink-500":
		return ui.Hex("#6366f1"), ui.Hex("#ec4899"), ""
	}
	if strings.HasPrefix(pref, "gradient:") {
		return ui.Hex("#c7d2fe"), ui.Hex("#fbcfe8"), ""
	}
	if pref != "" {
		return ui.Color{}, ui.Color{}, pref
	}
	return ui.Hex("#c7d2fe"), ui.Hex("#fbcfe8"), ""
}

// clampF keeps v between lo and hi.
func clampF(v, lo, hi float32) float32 { return max(lo, min(hi, v)) }

var _ = math.Abs

// fmFor returns the file manager state of a window.
func (a *app) fmFor(w *winInst) *fmState {
	if w != nil && w.fm != nil {
		return w.fm
	}
	return a.fmState()
}

// withFM runs fn with f as the file manager the app's actions work on.
func (a *app) withFM(f *fmState, fn func()) {
	prev := a.curFM
	a.curFM = f
	fn()
	a.curFM = prev
}

// fmOpenFirst opens what a file window has chosen.
func (a *app) fmOpenFirst() {
	t := a.fmActive()
	one := a.fmCurrent(t)
	if one != nil {
		a.fmOpen(*one)
	}
}

// openTrashWindow opens a file manager window showing the trash.
func (a *app) openTrashWindow() {
	w := a.deskOpen("files")
	if w == nil || w.fm == nil {
		return
	}
	a.withFM(w.fm, func() {
		a.fmOpenTrash()
		a.fmLoadTrash()
	})
}

// deskNewDesktopFolder makes a folder on the desktop: the server's
// ~/Desktop folder.
func (a *app) deskNewDesktopFolder() {
	a.deskNewOnDesktop("folder")
}

// deskNewDesktopFile makes a file on the desktop.
func (a *app) deskNewDesktopFile() {
	a.deskNewOnDesktop("file")
}

// deskNewOnDesktop makes a file or folder in ~/Desktop, naming it at
// once in a file window that shows the folder.
func (a *app) deskNewOnDesktop(kind string) {
	if a.api == nil {
		return
	}
	node := a.nodeID
	if node == "" {
		node = "local_1"
	}
	go func() {
		name := "New Folder"
		if kind == "file" {
			name = "New File.txt"
		}
		dir := "~/Desktop"
		_ = a.api.Mkdir(node, "~", "Desktop")
		var err error
		if kind == "folder" {
			err = a.api.Mkdir(node, dir, name)
		} else {
			err = a.api.Create(node, dir, name)
		}
		a.win.Update(func() {
			if err != nil {
				a.notify(api.ErrorMessage(err), "error")
				return
			}
			w := a.deskOpen("files")
			if w != nil && w.fm != nil {
				a.withFM(w.fm, func() {
					a.fmGo(node, dir)
				})
			}
		})
	}()
}

// enterDesktop opens the desktop once the client is signed in: the apps
// it starts with, and the first data they show.
func (a *app) enterDesktop() {
	a.deskInit()
	a.desk.wins = nil
	a.desk.focus = 0
	a.deskLoaded = false
	a.deskLoading = false
	a.deskWatchOn = false
	a.deskFiles = nil
	a.deskSel.Clear()
	a.deskThumbs = map[string]*ui.Bitmap{}
	a.deskThumbing = map[string]bool{}
	a.refreshOverview()
	a.refreshSidebar()
	a.loadTasks()
	a.loadDocker()
	a.loadConversations()
	// The desktop comes back as it was left: its windows, their places and
	// the folders each file manager browsed.
	if !a.deskRestoreSession() {
		a.deskOpen("files")
	}
	a.fmLoadTrashCount()
	// the wallpaper preference the server keeps
	go func() {
		if a.api == nil {
			return
		}
		prefs, err := a.api.Preferences()
		if err != nil {
			return
		}
		wall, _ := prefs["wallpaperUrl"].(string)
		dockSize, _ := prefs["dockSize"].(string)
		a.win.Update(func() {
			a.wallpaper = wall
			_ = dockSize
		})
	}()
}
