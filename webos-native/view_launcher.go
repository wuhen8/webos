package main

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

// The launcher: the Launchpad, a grid of every app the desktop offers, and
// Spotlight, a search over the apps, the files of the home folder and the
// system's own actions, opened with a key as an operating system's is.

// launcherState is the launcher's own state: whether it shows, which of its
// two faces it shows, what was typed, and the files the search found.
type launcherState struct {
	Open   bool
	Kind   string // "spotlight" or "pad"
	Query  string
	Sel    int
	Files  []api.FileInfo
	Seq    int
	Busy   bool // a search is running
	Redo   bool // what was typed changed while it ran
}

// launchItem is one line of Spotlight's results, or one tile of the
// Launchpad.
type launchItem struct {
	Group string
	Title string
	Sub   string
	Icon  string
	From  ui.Color
	To    ui.Color
	Flat  bool // a file: its kind's icon on a quiet tile
	Color ui.Color
	Run   func()
}

func (a *app) openSpotlight() {
	a.launch.Open = true
	a.launch.Kind = "spotlight"
	a.launch.Query = ""
	a.launch.Sel = 0
	a.launch.Files = nil
}

func (a *app) openLaunchpad() {
	a.launch.Open = true
	a.launch.Kind = "pad"
	a.launch.Query = ""
	a.launch.Sel = 0
}

func (a *app) closeLauncher() {
	a.launch.Open = false
	a.launch.Query = ""
	a.launch.Files = nil
	a.launch.Seq++
}

// shellKeys handles the keys of the desktop itself, whichever window has
// the focus: the launcher's own.
func (a *app) shellKeys(c *ui.Context) {
	if a.launch.Open || a.editorOpen || a.previewKind != "" || a.confirm.Open ||
		a.shareOpen || a.offlineOpen {
		return
	}
	switch {
	case c.Shortcut(ui.Cmd, ui.KeySpace), c.Shortcut(ui.Ctrl, ui.KeySpace):
		a.openSpotlight()
	case c.Shortcut(0, ui.KeyF4):
		a.openLaunchpad()
	}
}

// ---------- what Spotlight lists ----------

// launchActions are the system's own commands Spotlight offers, as the
// system menu's are.
func (a *app) launchActions() []launchItem {
	accent := ui.Hex("#6366f1")
	soft := ui.Hex("#8b5cf6")
	return []launchItem{
		{Group: "Actions", Title: "New Finder Window", Sub: "Open a file manager window", Icon: "folder",
			From: ui.Hex("#60a5fa"), To: ui.Hex("#2563eb"), Run: func() { a.deskOpen("files") }},
		{Group: "Actions", Title: "New Folder on Desktop", Sub: "Make a folder in ~/Desktop", Icon: "folder-plus",
			From: ui.Hex("#60a5fa"), To: ui.Hex("#2563eb"), Run: func() { a.deskNewDesktopFolder() }},
		{Group: "Actions", Title: "New Terminal Window", Sub: "A shell on the server", Icon: "terminal",
			From: ui.Hex("#4b5563"), To: ui.Hex("#111827"), Run: func() { a.deskOpen("terminal") }},
		{Group: "Actions", Title: "System Settings", Sub: "Connection and appearance", Icon: "settings",
			From: ui.Hex("#94a3b8"), To: ui.Hex("#475569"), Run: func() { a.deskOpen("settings") }},
		{Group: "Actions", Title: "Toggle Appearance", Sub: "Light and dark", Icon: "moon",
			From: accent, To: soft, Run: func() { a.toggleTheme() }},
		{Group: "Actions", Title: "Activity", Sub: "Background jobs", Icon: "activity",
			From: ui.Hex("#fb923c"), To: ui.Hex("#dc2626"), Run: func() { a.deskOpen("tasks") }},
		{Group: "Actions", Title: "System Monitor", Sub: "Load, memory and disks", Icon: "gauge",
			From: ui.Hex("#34d399"), To: ui.Hex("#0f766e"), Run: func() { a.deskOpen("system") }},
		{Group: "Actions", Title: "Open Trash", Sub: "What the server's trash holds", Icon: "trash-2",
			From: ui.Hex("#94a3b8"), To: ui.Hex("#475569"), Run: func() { a.openTrashWindow() }},
		{Group: "Actions", Title: "Sign Out", Sub: "Leave this server", Icon: "log-out",
			From: ui.Hex("#94a3b8"), To: ui.Hex("#475569"), Run: func() { a.logout() }},
	}
}

// launchItems is what the launcher lists: every app, the files the search
// found, and the actions that match what was typed.
func (a *app) launchItems() []launchItem {
	q := strings.ToLower(strings.TrimSpace(a.launch.Query))
	match := func(s string) bool { return q == "" || strings.Contains(strings.ToLower(s), q) }

	var out []launchItem
	for _, d := range appDefs {
		if !match(d.Name) && !match(d.ID) {
			continue
		}
		id := d.ID
		out = append(out, launchItem{
			Group: "Applications", Title: d.Name, Sub: "Application",
			Icon: d.Icon, From: d.From, To: d.To,
			Run: func() { a.deskOpen(id) },
		})
	}
	for _, f := range a.launch.Files {
		f := f
		if !match(f.Name) {
			continue
		}
		out = append(out, launchItem{
			Group: "Files", Title: f.Name, Sub: fmSpotPath(f.Path),
			Icon: a.fmIcon(f), Flat: true, Color: deskIconColor(f),
			Run: func() { a.deskOpenFile(f) },
		})
	}
	for _, it := range a.launchActions() {
		if !match(it.Title) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// fmSpotPath names a file's folder the way Spotlight shows it.
func fmSpotPath(p string) string {
	dir := path.Dir(p)
	if dir == "~" {
		return "Home"
	}
	if strings.HasPrefix(dir, "~/") {
		return strings.Replace(dir, "~", "Home", 1)
	}
	return dir
}

// launchMove walks the results.
func (a *app) launchMove(d int) {
	n := len(a.launchItems())
	if n == 0 {
		a.launch.Sel = 0
		return
	}
	a.launch.Sel = (a.launch.Sel + d + n) % n
}

// launchRun runs what the launcher has chosen.
func (a *app) launchRun() {
	items := a.launchItems()
	if len(items) == 0 {
		return
	}
	if a.launch.Sel < 0 || a.launch.Sel >= len(items) {
		a.launch.Sel = 0
	}
	it := items[a.launch.Sel]
	a.closeLauncher()
	if it.Run != nil {
		it.Run()
	}
}

// launchSearch looks through the home folder for what was typed. The
// server's index answers first; a server without one is walked instead,
// as the file manager's own deep search does.
func (a *app) launchSearch() {
	q := strings.TrimSpace(a.launch.Query)
	if a.api == nil || len(q) < 2 {
		a.launch.Files = nil
		return
	}
	if a.launch.Busy {
		a.launch.Redo = true
		return
	}
	a.launch.Busy, a.launch.Redo = true, false
	a.launch.Seq++
	seq := a.launch.Seq
	node := a.deskNode()
	go func() {
		res, err := a.api.Search(node, "~", q)
		if err == nil && len(res) == 0 {
			res = a.fmWalkSearch(node, "~", q)
		}
		a.win.Update(func() {
			a.launch.Busy = false
			if seq != a.launch.Seq {
				return
			}
			if err != nil {
				a.launch.Files = nil
			} else {
				a.launch.Files = res
			}
			if a.launch.Redo && a.launch.Open {
				a.launchSearch()
			}
		})
	}()
}

// ---------- drawing ----------

// viewLauncher draws the launcher over the desktop.
func (a *app) viewLauncher(c *ui.Context, p palette) {
	if !a.launch.Open {
		return
	}
	open := a.launch.Open
	ui.Modal(c, &open, func() {
		if a.launch.Kind == "pad" {
			a.viewLaunchpad(c, p)
			return
		}
		a.viewSpotlight(c, p)
	})
	if !open {
		a.closeLauncher()
	}
}

// viewSpotlight draws the search palette: a field, and the results below
// it, the chosen one lit.
func (a *app) viewSpotlight(c *ui.Context, p palette) {
	t := p.T
	items := a.launchItems()
	if a.launch.Sel >= len(items) {
		a.launch.Sel = max(0, len(items)-1)
	}

	ui.Column(c).Width(640).Radius(14).Background(p.Card).Border(1, p.CardBorder).
		Shadow(0, 24, 60, -8, ui.RGBA(0, 0, 0, 0.35)).Clip().Children(func() {
		ui.Row(c).Padding(12, 14).Gap(10).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.CardBorder).Children(func() {
			ui.Icon(c, icons.Get("search")).FontSize(18).TextColor(t.TextMuted)
			in := ui.TextInputBase(c, &a.launch.Query).Grow(1).FontSize(17).AutoFocus().
				Placeholder("Search apps, files and actions")
			in.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyDown:
					a.launchMove(1)
					return true
				case ui.KeyUp:
					a.launchMove(-1)
					return true
				case ui.KeyEnter:
					a.launchRun()
					return true
				case ui.KeyEscape:
					a.closeLauncher()
					return true
				}
				return false
			})
			if in.Changed() {
				a.launch.Sel = 0
				a.launchSearch()
			}
			if a.launch.Busy {
				ui.Spinner(c).Size(13, 13).TextColor(t.TextMuted)
			}
			ui.Text(c, "esc").FontSize(10).TextColor(t.TextMuted).
				Padding(2, 5).Radius(4).Background(p.Code)
		})

		if len(items) == 0 {
			ui.Column(c).Padding(24).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Get("search")).Size(22, 22).TextColor(t.TextMuted)
				ui.Text(c, "No results").FontSize(13)
				ui.Text(c, "Try a file's name, an app, or an action.").FontSize(11).TextColor(t.TextMuted)
			})
		} else {
			ui.Scroll(c).Height(370).Children(func() {
				ui.Column(c).Padding(6).Gap(1).Children(func() {
					group := ""
					for i, it := range items {
						i, it := i, it
						if it.Group != group {
							group = it.Group
							ui.Text(c, strings.ToUpper(group)).FontSize(9).Bold().
								LetterSpacing(0.6).TextColor(t.TextMuted).Padding(8, 10, 4, 10)
						}
						row := ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(6, 8).
							Radius(8).Cursor(ui.CursorPointer).Label(it.Title)
						switch {
						case i == a.launch.Sel:
							row.Background(p.AccentSoft)
						case row.Hovered():
							row.Background(p.Hover)
							a.launch.Sel = i
						}
						row.Children(func() {
							tile := ui.Box(c).Size(28, 28).Radius(7)
							if it.Flat {
								tile.Background(p.Code).Border(1, p.CodeBorder)
							} else {
								tile.Gradient(it.From, it.To, 145)
							}
							tile.Center().Children(func() {
								col := ui.Hex("#ffffff")
								if it.Flat {
									col = it.Color
								}
								ui.Icon(c, icons.Get(it.Icon)).Size(15, 15).TextColor(col)
							})
							ui.Column(c).Gap(0).Grow(1).Children(func() {
								ui.Text(c, it.Title).FontSize(13).SingleLine()
								if it.Sub != "" {
									ui.Text(c, it.Sub).FontSize(10.5).TextColor(t.TextMuted).SingleLine()
								}
							})
							if i == a.launch.Sel {
								ui.Text(c, "↩").FontSize(11).TextColor(t.TextMuted)
							} else {
								ui.Text(c, it.Group).FontSize(9.5).TextColor(t.TextMuted)
							}
						})
						if row.Clicked() {
							a.launch.Sel = i
							a.launchRun()
							return
						}
					}
				})
			})
		}

		ui.Row(c).Padding(7, 12).Gap(14).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(p.CardBorder).Children(func() {
			hint := func(k, what string) {
				ui.Text(c, k).FontSize(9.5).TextColor(t.TextMuted).Padding(1, 4).Radius(3).
					Background(p.Code)
				ui.Text(c, what).FontSize(9.5).TextColor(t.TextMuted)
			}
			hint("↑↓", "move")
			hint("↩", "open")
			hint("esc", "close")
			ui.Spacer(c)
			if a.launch.Busy {
				ui.Text(c, "Searching…").FontSize(9.5).TextColor(t.TextMuted)
			} else if n := len(a.launch.Files); n > 0 {
				ui.Textf(c, "%s found", fmCount(n)).FontSize(9.5).TextColor(t.TextMuted)
			}
		})
	})
}

// viewLaunchpad draws every app as a grid of tiles, as an operating
// system's Launchpad does.
func (a *app) viewLaunchpad(c *ui.Context, p palette) {
	w, h := a.desktopSize()
	pw := min(w-120, 960)
	ph := min(h-topBarH-dockH-80, 580)
	q := strings.ToLower(strings.TrimSpace(a.launch.Query))

	ui.Column(c).Width(pw).Height(ph).Padding(22).Gap(16).Radius(22).
		Background(ui.RGBA(28, 28, 34, 0.62)).Border(1, ui.RGBA(255, 255, 255, 0.16)).
		Shadow(0, 30, 80, -10, ui.RGBA(0, 0, 0, 0.45)).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Spacer(c)
			box := ui.Row(c).Gap(8).AlignItems(ui.Center).Width(320).Padding(7, 12).Radius(9).
				Background(ui.RGBA(255, 255, 255, 0.12))
			box.Children(func() {
				ui.Icon(c, icons.Get("search")).FontSize(14).TextColor(ui.RGBA(255, 255, 255, 0.7))
				in := ui.TextInputBase(c, &a.launch.Query).Grow(1).FontSize(13).AutoFocus().
					Placeholder("Search apps").PlaceholderColor(ui.RGBA(255, 255, 255, 0.45))
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape {
						a.closeLauncher()
						return true
					}
					return false
				})
				if in.Changed() {
					a.launch.Sel = 0
				}
			})
			ui.Spacer(c)
		})

		ui.Scroll(c).Grow(1).Children(func() {
			ui.Row(c).Wrap().Gap(10).Justify(ui.Center).Children(func() {
				for _, d := range appDefs {
					d := d
					if q != "" && !strings.Contains(strings.ToLower(d.Name), q) {
						continue
					}
					tile := ui.Column(c).Width(112).Gap(9).AlignItems(ui.Center).
						Padding(10, 6).Radius(14).Cursor(ui.CursorPointer).Label(d.Name).Tooltip(d.Name)
					if tile.Hovered() {
						tile.Background(ui.RGBA(255, 255, 255, 0.12))
					}
					tile.Children(func() {
						ui.Box(c).Size(68, 68).Radius(17).Gradient(d.From, d.To, 145).
							Shadow(0, 8, 18, -4, ui.RGBA(0, 0, 0, 0.45)).Center().Children(func() {
							ui.Icon(c, icons.Get(d.Icon)).Size(32, 32).TextColor(ui.Hex("#ffffff"))
						})
						ui.Text(c, d.Name).FontSize(11.5).TextColor(ui.Hex("#ffffff")).
							TextShadow(0, 1, 3, ui.RGBA(0, 0, 0, 0.5)).MaxLines(1).TextAlign(ui.Center)
					})
					if tile.Clicked() {
						a.closeLauncher()
						a.deskOpen(d.ID)
					}
				}
			})
		})
	})
}
