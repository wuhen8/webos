package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"webos-native/internal/icons"
)

// viewDesktop draws the operating system's shell: the wallpaper, the menu
// bar, the windows and the dock.

func (a *app) viewDesktop(c *ui.Context) {
	a.deskInit()
	p := a.palette()
	w, h := c.Size()
	a.lastW, a.lastH = w, h

	// The desktop's own keys: Spotlight and the Launchpad open over
	// whatever window the user works in.
	a.shellKeys(c)
	// and its own memory: the windows, saved a moment after they settle
	a.deskSaveTick()

	ui.Box(c).Fill().Children(func() {
		a.viewWallpaper(c, p)

		// the desktop's own contents, under the windows
		a.viewDeskIcons(c, p)

		// the windows, each absolutely placed in the desktop area
		for _, win := range a.desk.wins {
			if win.Min {
				continue
			}
			a.viewWindow(c, p, win, w, h)
		}

		a.viewSnapHint(c, p, w, h)
		a.viewTopBar(c, p, w)
		a.viewDock(c, p, w, h)
	})

	// floating layers above the desktop
	a.viewToasts(c, p)
	a.viewConfirm(c, p)
	if a.editorOpen {
		a.viewEditor(c, p)
	}
	if a.previewKind != "" {
		a.viewPreview(c, p)
	}
	if a.dockerLogsID != "" {
		a.viewLogs(c, p)
	}
	a.viewShare(c, p)
	a.viewOffline(c, p)
	a.viewLauncher(c, p)
}

// viewWallpaper paints the desktop background: the server's wallpaper
// preference, a gradient or a picture, or the default gradient.
func (a *app) viewWallpaper(c *ui.Context, p palette) {
	from, to, url := wallColors(a.wallpaper)
	bg := ui.Box(c).Absolute().Left(0).Top(topBarH).FillWidth().FillHeight()
	if url != "" {
		bg.Background(ui.Hex("#1e1e22"))
		netimage.Image(c, url, netimage.Options{Fit: ui.Cover}).
			Absolute().Left(0).Top(topBarH).FillWidth().FillHeight()
		return
	}
	if p.T.Dark {
		from, to = ui.Hex("#1e1b4b"), ui.Hex("#0b1020")
		if a.wallpaper != "" && strings.HasPrefix(a.wallpaper, "gradient:") {
			from, to = dim(from), dim(to)
		}
	}
	bg.Gradient(from, to, 135)
}

func dim(c ui.Color) ui.Color {
	return ui.RGBA(uint8(float32(c.R)*0.35), uint8(float32(c.G)*0.35), uint8(float32(c.B)*0.35), float32(c.A)/255)
}

// viewWindow draws one window: its title bar with the app's mark, its
// content, the edges that resize it, and the shadow that lifts it.
func (a *app) viewWindow(c *ui.Context, p palette, w *winInst, sw, sh float32) {
	def := appDefOf(w.App)
	active := a.deskActive() != nil && a.deskActive().ID == w.ID
	if active {
		a.desk.focus = w.ID
	}

	w.X = clampF(w.X, -w.W+120, sw-120)
	w.Y = clampF(w.Y, -20, max(0, sh-topBarH-dockH-40))

	radius := float32(11)
	if w.Max {
		radius = 0
	}
	frame := ui.Column(c).Absolute().Left(w.X).Top(topBarH+w.Y).Width(w.W).Height(w.H).
		Radius(radius).Background(p.Card).Clip().
		Border(1, p.CardBorder).ZIndex(w.Z)
	if !w.Max {
		frame.Shadow(0, 18, 44, -6, ui.RGBA(0, 0, 0, 0.34))
	} else {
		frame.Shadow(0, 8, 24, -8, ui.RGBA(0, 0, 0, 0.28))
	}
	if active {
		frame.Border(1, ui.RGBA(0, 0, 0, 0.18))
	}

	frame.Children(func() {
		if frame.PressedInside() {
			a.deskFocus(w)
		}
		a.viewWindowTitle(c, p, w, def, active)
		// the content
		ui.Box(c).Grow(1).Clip().Children(func() {
			a.viewApp(c, p, w)
		})
	})

	// the edges that resize it
	if !w.Max {
		a.viewResizeEdges(c, w)
	}
}

// viewWindowTitle draws the title bar: the traffic lights, the app's name
// and what it shows, and the buttons that minimize and zoom it.
func (a *app) viewWindowTitle(c *ui.Context, p palette, w *winInst, def *appDef, active bool) {
	t := p.T
	bar := ui.Row(c).Height(winTitleH).PaddingX(12).Gap(10).AlignItems(ui.Center).
		Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.SidebarLine)
	if !active {
		bar.Background(mixColor(p.Card, p.Sidebar, 0.55))
	}
	bar.Children(func() {
		// the traffic lights
		for i, col := range []ui.Color{ui.Hex("#ff5f57"), ui.Hex("#febc2e"), ui.Hex("#28c840")} {
			dot := ui.Box(c).Size(12, 12).Radius(6).Background(col).Cursor(ui.CursorPointer).
				Tooltip([]string{"Close", "Minimize", "Zoom"}[i])
			if !active {
				dot.Background(mixColor(col, p.Card, 0.55))
			}
			if dot.Clicked() {
				switch i {
				case 0:
					a.deskClose(w)
				case 1:
					a.deskMinimize(w)
				case 2:
					a.deskToggleMax(w)
				}
				return
			}
		}
		ui.Box(c).Width(4)
		// the app's mark and name
		ui.Box(c).Size(18, 18).Radius(5).Gradient(def.From, def.To, 135).Center().Children(func() {
			ui.Icon(c, icons.Get(def.Icon)).Size(11, 11).TextColor(ui.Hex("#ffffff"))
		})
		title := a.windowTitle(w)
		tx := ui.Text(c, title).FontSize(12.5).Bold().SingleLine().Grow(1)
		if !active {
			tx.TextColor(t.TextMuted)
		}
		_ = tx
		// the controls at the end, for the pointer
		if ui.Button(c, "").Label("Minimize").Tooltip("Minimize").Children(func() {
			ui.Icon(c, icons.Get("minus")).FontSize(13)
		}).Clicked() {
			a.deskMinimize(w)
		}
		if ui.Button(c, "").Label("Zoom").Tooltip("Zoom").Children(func() {
			icon := "square"
			if w.Max {
				icon = "copy"
			}
			ui.Icon(c, icons.Get(icon)).FontSize(12)
		}).Clicked() {
			a.deskToggleMax(w)
		}
	})

	// dragging the title bar moves the window; letting it go near an edge
	// snaps it there, and a double click zooms it.
	if dx, dy, held := bar.Dragged(); held {
		if dx != 0 || dy != 0 {
			if w.Max {
				// a maximized window dragged comes back to its size
				ratio := float32(0)
				if w.W > 0 {
					ratio = clampF(dx/w.W, 0, 1)
				}
				w.Max = false
				w.W, w.H = w.Prev.W, w.Prev.H
				if w.W <= 0 {
					w.W = def.W
					w.H = def.H
				}
				w.X = clampF(dx-w.W*ratio, 0, a.lastW-w.W)
			} else {
				w.X += dx
				w.Y += dy
			}
		}
		px, py, _ := bar.PointerPosition()
		zone := snapZone(w.X+px, topBarH+w.Y+py, a.lastW, a.lastH)
		a.desk.snap = zone
	}
	if _, _, ok := bar.DragEnded(); ok {
		if a.desk.snap != "" {
			a.deskSnap(w, a.desk.snap)
		}
		a.desk.snap = ""
	}
	if bar.DoubleClicked() {
		a.deskToggleMax(w)
	}
	bar.Cursor(ui.CursorDefault)
}

// windowTitle is what a window's title bar says: the app, and for the file
// manager the folder it shows.
func (a *app) windowTitle(w *winInst) string {
	def := appDefOf(w.App)
	if w.fm != nil {
		t := a.fmActiveIn(w.fm)
		if len(w.fm.Tabs) > 1 {
			return fmt.Sprintf("%s — %s", fmTitle(t), def.Name)
		}
		return fmTitle(t)
	}
	switch w.App {
	case "chat":
		if a.chatConvID != "" {
			return "Assistant"
		}
	}
	return def.Name
}

// viewApp draws an app inside its window.
func (a *app) viewApp(c *ui.Context, p palette, w *winInst) {
	switch w.App {
	case "files":
		a.viewFilesWindow(c, p, w)
	case "terminal":
		a.viewTerminal(c, p)
	case "docker":
		a.viewDocker(c, p)
	case "chat":
		a.viewChat(c, p)
	case "tasks":
		a.viewTasks(c, p)
	case "system":
		a.viewDashboard(c, p)
	case "settings":
		a.viewSettings(c, p)
	case "web":
		a.viewWeb(c, p)
	default:
		emptyState(c, p, "app-window", "Nothing here", "This app has no window yet.")
	}
}

// viewResizeEdges draws the eight handles that resize a window.
func (a *app) viewResizeEdges(c *ui.Context, w *winInst) {
	type edge struct {
		left, top, right, bottom bool
		cursor                   ui.Cursor
	}
	edges := []edge{
		{left: true, top: true, cursor: ui.CursorResizeNWSE},
		{right: true, top: true, cursor: ui.CursorResizeNESW},
		{left: true, bottom: true, cursor: ui.CursorResizeNESW},
		{right: true, bottom: true, cursor: ui.CursorResizeNWSE},
		{left: true, cursor: ui.CursorResizeEW},
		{right: true, cursor: ui.CursorResizeEW},
		{top: true, cursor: ui.CursorResizeNS},
		{bottom: true, cursor: ui.CursorResizeNS},
	}
	for _, e := range edges {
		el := ui.Box(c).Absolute().Cursor(e.cursor)
		g := edgeGrab
		// place the handle over the window's border
		switch {
		case e.left && e.top:
			el.Left(w.X-g/2).Top(topBarH+w.Y-g/2).Size(g+4, g+4)
		case e.right && e.top:
			el.Left(w.X+w.W-g/2).Top(topBarH+w.Y-g/2).Size(g+4, g+4)
		case e.left && e.bottom:
			el.Left(w.X-g/2).Top(topBarH+w.Y+w.H-g/2).Size(g+4, g+4)
		case e.right && e.bottom:
			el.Left(w.X+w.W-g/2).Top(topBarH+w.Y+w.H-g/2).Size(g+4, g+4)
		case e.left:
			el.Left(w.X-g/2).Top(topBarH+w.Y+g).Width(g+2).Height(w.H-2*g)
		case e.right:
			el.Left(w.X+w.W-g/2).Top(topBarH+w.Y+g).Width(g+2).Height(w.H-2*g)
		case e.top:
			el.Left(w.X+g).Top(topBarH+w.Y-g/2).Width(w.W-2*g).Height(g+2)
		case e.bottom:
			el.Left(w.X+g).Top(topBarH+w.Y+w.H-g/2).Width(w.W-2*g).Height(g+2)
		}
		el.ZIndex(w.Z + 1)
		if dx, dy, ok := el.Dragged(); ok {
			def := appDefOf(w.App)
			minW, minH := def.MinW, def.MinH
			if minW <= 0 {
				minW = minWinW
			}
			if minH <= 0 {
				minH = minWinH
			}
			if e.left {
				nw := w.W - dx
				if nw >= minW {
					w.X += dx
					w.W = nw
				}
			}
			if e.right {
				w.W = max(minW, w.W+dx)
			}
			if e.top {
				nh := w.H - dy
				if nh >= minH {
					w.Y += dy
					w.H = nh
				}
			}
			if e.bottom {
				w.H = max(minH, w.H+dy)
			}
			w.Max = false
		}
		if el.DoubleClicked() {
			a.deskToggleMax(w)
		}
	}
}

// viewSnapHint shows where a dragged window will land.
func (a *app) viewSnapHint(c *ui.Context, p palette, w, h float32) {
	if a.desk == nil || a.desk.snap == "" {
		return
	}
	usableH := h - topBarH - dockH + 6
	var r ui.Rect
	switch a.desk.snap {
	case "left":
		r = ui.Rect{X: 4, Y: 0, W: w/2 - 8, H: usableH}
	case "right":
		r = ui.Rect{X: w/2 + 4, Y: 0, W: w/2 - 8, H: usableH}
	default:
		r = ui.Rect{X: 0, Y: 0, W: w, H: usableH}
	}
	ui.Box(c).Absolute().Left(r.X).Top(topBarH+r.Y).Width(r.W).Height(r.H).Radius(12).
		Background(ui.RGBA(90, 140, 255, 0.18)).
		Border(2, ui.RGBA(90, 140, 255, 0.6)).ZIndex(5)
}

// viewTopBar draws the menu bar: the system menu, the active app's menus,
// the clock and the status.
func (a *app) viewTopBar(c *ui.Context, p palette, sw float32) {
	dark := p.T.Dark
	bg := ui.RGBA(255, 255, 255, 0.72)
	fg := ui.Hex("#1c1c21")
	muted := ui.RGBA(0, 0, 0, 0.55)
	if dark {
		bg = ui.RGBA(20, 20, 24, 0.66)
		fg = ui.Hex("#f2f2f4")
		muted = ui.RGBA(255, 255, 255, 0.6)
	}

	ui.Row(c).Absolute().Left(0).Top(0).Width(sw).Height(topBarH).PaddingX(10).Gap(2).
		AlignItems(ui.Center).Background(bg).BorderWidth(0, 0, 1, 0).
		BorderColor(ui.RGBA(0, 0, 0, 0.08)).ZIndex(9000).Children(func() {

		// the system menu
		menuButton := func(label string, build func(m *ui.Menu)) {
			ui.ButtonBase(c).Label(label).Padding(3, 9).Radius(5).Cursor(ui.CursorDefault).
				Children(func() {
					ui.Text(c, label).FontSize(12.5).TextColor(fg)
				}).
				PopoverMenuButton(build)
		}
		menuButton("WebOS", func(m *ui.Menu) {
			if m.Item("About This Computer").Chosen() {
				a.deskOpen("system")
			}
			m.Separator()
			if m.Item("Spotlight Search…").Shortcut(ui.Cmd, ui.KeySpace).Chosen() {
				a.openSpotlight()
			}
			if m.Item("Launchpad").Shortcut(0, ui.KeyF4).Chosen() {
				a.openLaunchpad()
			}
			m.Separator()
			if m.Item("System Settings…").Shortcut(ui.Cmd, ui.KeyComma).Chosen() {
				a.deskOpen("settings")
			}
			if m.Item("Appearance").Subtitle(a.appearanceName()).Chosen() {
				a.toggleTheme()
			}
			m.Separator()
			if m.Item("Open Web Desktop").Chosen() {
				a.deskOpen("web")
			}
			m.Separator()
			if m.Item("Sign Out").Chosen() {
				a.logout()
			}
		})

		// the active app's menus
		active := a.deskActive()
		if active != nil {
			def := appDefOf(active.App)
			menuButton(def.Name, func(m *ui.Menu) {
				if m.Item("New Window").Shortcut(ui.Cmd, ui.KeyN).Chosen() {
					a.deskOpen(active.App)
				}
				if m.Item("Close Window").Shortcut(ui.Cmd, ui.KeyW).Chosen() {
					a.deskClose(active)
				}
				m.Separator()
				if m.Item("Hide").Shortcut(ui.Cmd, ui.KeyH).Chosen() {
					a.deskMinimize(active)
				}
			})
			switch active.App {
			case "files":
				menuButton("File", func(m *ui.Menu) {
					f := a.fmFor(active)
					tt := a.fmActiveIn(f)
					if m.Item("New Window").Shortcut(ui.Cmd|ui.Shift, ui.KeyN).Chosen() {
						a.deskOpen("files")
					}
					if m.Item("New Tab").Shortcut(ui.Cmd, ui.KeyT).Chosen() {
						a.withFM(f, func() { a.fmNewTab() })
					}
					if m.Item("New Folder").Shortcut(ui.Cmd|ui.Shift, ui.KeyN).Chosen() {
						a.withFM(f, func() { a.fmNew("folder") })
					}
					m.Separator()
					targets := a.fmTargetsIn(f, tt)
					if m.Item("Open").Disabled(len(targets) == 0).Chosen() {
						a.withFM(f, func() { a.fmOpenFirst() })
					}
					if m.Item("Get Info").Disabled(len(targets) == 0).Chosen() {
						a.withFM(f, func() { f.Details = true })
					}
					if m.Item("Compress").Disabled(len(targets) == 0).Chosen() {
						a.withFM(f, func() { a.fmCompress(a.fmTargets(tt)) })
					}
					m.Separator()
					if m.Item("Move to Trash").Disabled(len(targets) == 0).Danger().Chosen() {
						a.withFM(f, func() { a.fmAskDelete(a.fmTargets(tt)) })
					}
				})
				menuButton("View", func(m *ui.Menu) {
					f := a.fmFor(active)
					if m.Item("as Icons").Radio(f.Grid).Chosen() {
						a.withFM(f, func() { a.fmToggleGrid() })
					}
					if m.Item("as List").Radio(!f.Grid).Chosen() {
						a.withFM(f, func() { a.fmToggleGrid() })
					}
					m.Separator()
					if m.Item("Show Details").Checked(f.Details).Chosen() {
						a.withFM(f, func() { a.fmToggleDetails() })
					}
					if m.Item("Show Places").Checked(f.Rail).Chosen() {
						f.Rail = !f.Rail
					}
				})
			default:
				menuButton("View", func(m *ui.Menu) {
					if m.Item("Zoom").Shortcut(ui.Cmd|ui.Ctrl, ui.KeyF).Chosen() {
						a.deskToggleMax(active)
					}
				})
			}
			menuButton("Window", func(m *ui.Menu) {
				for _, x := range a.desk.wins {
					it := m.Item(a.windowTitle(x)).Radio(x.ID == active.ID)
					if it.Chosen() {
						a.deskFocus(x)
					}
				}
				m.Separator()
				if m.Item("Minimize").Shortcut(ui.Cmd, ui.KeyM).Chosen() {
					a.deskMinimize(active)
				}
				if m.Item("Zoom").Chosen() {
					a.deskToggleMax(active)
				}
				m.Separator()
				if m.Item("Close All Windows").Chosen() {
					for _, x := range append([]*winInst{}, a.desk.wins...) {
						a.deskClose(x)
					}
				}
			})
		}

		ui.Spacer(c)

		// the clock
		now := time.Now()
		clock := ui.Text(c, now.Format("Mon Jan 2  15:04")).FontSize(12.5).TextColor(fg)
		clock.Cursor(ui.CursorDefault)
		clock.PopoverMenuButton(func(m *ui.Menu) {
			if m.Item("Activity").Chosen() {
				a.deskOpen("tasks")
			}
			if m.Item("System").Chosen() {
				a.deskOpen("system")
			}
		})
		c.After(time.Second - time.Duration(now.Nanosecond())*time.Nanosecond)

		ui.Box(c).Width(6)
		// status: the connection, the load, the user
		conn := ui.Row(c).Gap(4).AlignItems(ui.Center).Padding(2, 5).Radius(4).
			Tooltip(a.connTip()).Cursor(ui.CursorDefault)
		dot := ui.Hex("#16a34a")
		if a.client == nil || !a.client.State().Authorized {
			dot = ui.Hex("#d97706")
		}
		ui.Box(c).Size(7, 7).Radius(4).Background(dot)
		ui.Text(c, a.hostLabel()).FontSize(11).TextColor(muted).SingleLine()
		_ = conn
		ui.Box(c).Width(6)
		if cpu := getFloat(a.overview, "cpuUsage"); cpu > 0 {
			ui.Textf(c, "CPU %.0f%%", cpu).FontSize(11).TextColor(muted)
			ui.Box(c).Width(4)
		}
		user := ui.Text(c, initials(a.username)).FontSize(11).TextColor(muted)
		user.PopoverMenuButton(func(m *ui.Menu) {
			if m.Item(a.username).Subtitle("Signed in").Disabled(true).Chosen() {
			}
			m.Separator()
			if m.Item("System Settings…").Chosen() {
				a.deskOpen("settings")
			}
			if m.Item("Toggle Appearance").Chosen() {
				a.toggleTheme()
			}
			m.Separator()
			if m.Item("Sign Out").Chosen() {
				a.logout()
			}
		})
	})
}

func (a *app) appearanceName() string {
	if a.dark {
		return "Dark"
	}
	return "Light"
}

func (a *app) connTip() string {
	if a.client != nil && a.client.State().Authorized {
		return "Connected to " + a.hostLabel()
	}
	return "Reconnecting to " + a.hostLabel()
}

// viewDock draws the dock: the apps, with the running ones marked, and the
// magnification the pointer brings as it passes.
func (a *app) viewDock(c *ui.Context, p palette, sw, sh float32) {
	dark := p.T.Dark
	bg := ui.RGBA(255, 255, 255, 0.62)
	line := ui.RGBA(0, 0, 0, 0.10)
	if dark {
		bg = ui.RGBA(24, 24, 28, 0.62)
		line = ui.RGBA(255, 255, 255, 0.12)
	}

	items := make([]*appDef, 0, len(appDefs))
	for _, d := range appDefs {
		if d.InDock {
			items = append(items, d)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Order < items[j].Order })

	const (
		tile  float32 = 46
		cell  float32 = 62
		gap   float32 = 2
	)
	// The Launchpad takes the first place of the dock, as on a desktop.
	dockW := float32(len(items)+1)*(cell+gap) - gap + 22
	x0 := (sw - dockW) / 2
	y0 := sh - dockH + 10

	// a translucent bar under the icons
	ui.Row(c).Absolute().Left(x0).Top(y0+2).Width(dockW).Height(dockH - 18).Radius(20).
		Background(bg).Border(1, line).ZIndex(8990).
		Shadow(0, 10, 30, -6, ui.RGBA(0, 0, 0, 0.25))

	// which icon the pointer is over, for the magnification
	hover := -1
	for i := 0; i <= len(items); i++ {
		box := ui.Box(c).Absolute().Left(x0+11+float32(i)*(cell+gap)).Top(y0).
			Width(cell).Height(dockH - 20).ZIndex(8991)
		if box.Hovered() {
			hover = i
		}
	}

	// the Launchpad
	padBox := ui.Box(c).Absolute().Left(x0+11).Top(y0).Width(cell).Height(dockH - 20).
		ZIndex(8991).Cursor(ui.CursorPointer).Label("Launchpad").Tooltip("Launchpad (F4)")
	padScale, padLift := float32(1), float32(0)
	switch abs(hover) {
	case 0:
		padScale, padLift = 1.34, 14
	case 1:
		padScale, padLift = 1.16, 6
	case 2:
		padScale, padLift = 1.06, 2
	}
	padBox.Children(func() {
		el := ui.Box(c).Absolute().Left((cell-tile)/2).Bottom(12+padLift).
			Width(tile).Height(tile).Radius(tile * 0.28).
			Gradient(ui.Hex("#f0f4f8"), ui.Hex("#c7d2fe"), 145).
			Shadow(0, 4, 10, -2, ui.RGBA(0, 0, 0, 0.35)).Center()
		if padScale != 1 {
			el.Scale(padScale, padScale).TransformOrigin(0.5, 1)
		}
		el.Children(func() {
			ui.Icon(c, icons.Get("layout-grid")).Size(24*padScale, 24*padScale).TextColor(ui.Hex("#4f46e5"))
		})
	})
	if padBox.Clicked() {
		a.openLaunchpad()
	}

	for i, d := range items {
		i, d := i, d
		// the apps follow the Launchpad
		i++
		bx := x0 + 11 + float32(i)*(cell+gap)
		box := ui.Box(c).Absolute().Left(bx).Top(y0).Width(cell).Height(dockH - 20).
			ZIndex(8991 + i).Cursor(ui.CursorPointer).Label(d.Name).Tooltip(d.Name)
		scale := float32(1)
		lift := float32(0)
		if hover >= 0 {
			switch abs(hover - i) {
			case 0:
				scale, lift = 1.34, 14
			case 1:
				scale, lift = 1.16, 6
			case 2:
				scale, lift = 1.06, 2
			}
		}
		box.Children(func() {
			tileEl := ui.Box(c).Absolute().Left((cell-tile)/2).Bottom(12+lift).
				Width(tile).Height(tile).Radius(tile * 0.28).
				Gradient(d.From, d.To, 145).
				Shadow(0, 4, 10, -2, ui.RGBA(0, 0, 0, 0.35)).
				Center()
			if scale != 1 {
				tileEl.Scale(scale, scale).TransformOrigin(0.5, 1)
			}
			tileEl.Children(func() {
				ui.Icon(c, icons.Get(d.Icon)).Size(24*scale, 24*scale).TextColor(ui.Hex("#ffffff"))
			})
			// the running mark
			running := len(a.winAppWindows(d.ID)) > 0
			if running {
				dot := ui.Hex("#3b82f6")
				if dark {
					dot = ui.Hex("#93c5fd")
				}
				ui.Box(c).Absolute().Left(cell/2-2).Bottom(5).Size(4, 4).Radius(2).Background(dot)
			}
		})
		if box.Clicked() {
			a.dockActivate(d.ID)
		}
		box.ContextMenu(func(m *ui.Menu) {
			if m.Item("Open").Chosen() {
				a.deskOpen(d.ID)
			}
			if m.Item("New Window").Disabled(d.Single).Chosen() {
				a.deskOpen(d.ID)
			}
			m.Separator()
			if m.Item("Show All Windows").Chosen() {
				for _, w := range a.winAppWindows(d.ID) {
					w.Min = false
				}
				if ws := a.winAppWindows(d.ID); len(ws) > 0 {
					a.deskFocus(ws[0])
				}
			}
			if m.Item("Quit").Disabled(len(a.winAppWindows(d.ID)) == 0).Danger().Chosen() {
				for _, w := range append([]*winInst{}, a.winAppWindows(d.ID)...) {
					a.deskClose(w)
				}
			}
		})
	}

	// the trash at the end
	trashX := x0 + dockW + 8
	ui.Row(c).Absolute().Left(trashX).Top(y0+2).Width(cell + 12).Height(dockH - 18).Radius(20).
		Background(bg).Border(1, line).ZIndex(8990)
	trash := ui.Box(c).Absolute().Left(trashX + 6).Top(y0).Width(cell).Height(dockH - 20).
		ZIndex(8992).Cursor(ui.CursorPointer).Label("Trash").Tooltip("Trash")
	trash.Children(func() {
		ui.Box(c).Absolute().Left((cell-tile)/2).Bottom(12).Width(tile).Height(tile).Radius(tile * 0.28).
			Background(ui.RGBA(120, 120, 130, 0.85)).Center().Children(func() {
			ui.Icon(c, icons.Get("trash-2")).Size(24, 24).TextColor(ui.Hex("#ffffff"))
		})
	})
	if trash.Clicked() {
		a.openTrashWindow()
	}
}

func mixColor(a, b ui.Color, t float32) ui.Color {
	mix := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t) }
	return ui.RGBA(mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B),
		float32(a.A)/255+(float32(b.A)/255-float32(a.A)/255)*t)
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

