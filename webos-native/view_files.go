package main

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

// fmDrag is what a row drags: the files, and the node they are on.
type fmDrag struct {
	Node  string
	Paths []string
	Cut   bool
}

// viewFiles draws the file manager: its own toolbar, tabs, places, the
// listing in either view, the details of what is chosen, and a status bar.
func (a *app) viewFiles(c *ui.Context, p palette) {
	a.viewFilesIn(c, p, a.fmState())
}

// viewFilesWindow draws a file manager window's content: its own state,
// and the places its tab is at, for the app to act on.
func (a *app) viewFilesWindow(c *ui.Context, p palette, w *winInst) {
	f := a.fmFor(w)
	a.viewFilesIn(c, p, f)
}

func (a *app) viewFilesIn(c *ui.Context, p palette, f *fmState) {
	a.fmInitState(f)
	prev := a.curFM
	a.curFM = f
	defer func() { a.curFM = prev }()

	t := a.fmActiveIn(f)
	a.nodeID, a.cwd = t.Node, t.Cwd

	ui.Column(c).Fill().Background(p.T.Background).Children(func() {
		a.fmToolbar(c, p, t)
		ui.Divider(c).Background(p.SidebarLine)
		a.fmTabStrip(c, p)

		ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			if f.Rail {
				a.fmRail(c, p, t)
			}
			ui.Column(c).Grow(1).Children(func() {
				if f.Trash {
					a.fmTrashBody(c, p)
				} else {
					a.fmBody(c, p, t)
				}
				a.fmStatusBar(c, p, t)
			})
			if f.Details && !f.Trash {
				a.fmDetailsPanel(c, p, t)
			}
		})
	})

	// The inline dialogs.
	a.fmPasswordDialog(c, p)
	a.fmUploadOverlay(c, p)
}

// ---------- toolbar ----------

func iconButton(c *ui.Context, icon, label, tip string) ui.Element {
	b := ui.Button(c, "").Label(label).Tooltip(tip).Children(func() {
		ui.Icon(c, icons.Get(icon)).FontSize(15)
	})
	return b
}

func (a *app) fmToolbar(c *ui.Context, p palette, t *fmTab) {
	f := a.fmState()
	tt := p.T
	ui.Row(c).Padding(8, 12).Gap(6).AlignItems(ui.Center).Background(p.Card).Children(func() {
		// history
		b := iconButton(c, "arrow-left", "Back", "Back (⌘[)")
		b.Disabled(!fmCanBack(t))
		if b.Clicked() {
			a.fmBack()
		}
		fw := iconButton(c, "arrow-right", "Forward", "Forward (⌘])")
		fw.Disabled(!fmCanForward(t))
		if fw.Clicked() {
			a.fmForward()
		}
		up := iconButton(c, "arrow-up", "Enclosing folder", "Enclosing folder (⌘↑)")
		up.Disabled(fmParent(t.Cwd) == t.Cwd)
		if up.Clicked() {
			a.fmUp()
		}

		ui.Box(c).Width(6)

		// the path, or the field typing one
		a.fmPathBar(c, p, t)

		ui.Spacer(c)

		// search
		search := ui.SearchField(c, &f.Query).Width(210).Placeholder("Search")
		if search.Changed() && f.Deep {
			// Typing again leaves the deep results for the filter.
			f.Deep, f.Results = false, nil
		}
		if search.Submitted() {
			a.fmDeepSearch()
		}
		if search.Focused() {
			f.Searching = true
		}

		// new
		ui.Button(c, "").Label("New").Tooltip("New item").
			Children(func() { ui.Icon(c, icons.Get("plus")).FontSize(15) }).
			PopoverMenu(func(m *ui.Menu) {
				if m.Item("New Folder").Shortcut(ui.Cmd|ui.Shift, ui.KeyN).Chosen() {
					a.fmNew("folder")
				}
				if m.Item("New File").Shortcut(ui.Cmd|ui.Shift, ui.KeyF).Chosen() {
					a.fmNew("file")
				}
				m.Separator()
				if m.Item("Upload File…").Shortcut(ui.Cmd, ui.KeyU).Chosen() {
					a.fmPickUpload()
				}
				if m.Item("Upload Folder…").Chosen() {
					a.fmPickUploadFolder()
				}
				if m.Item("Download from URL…").Chosen() {
					a.fmOpenOffline(t)
				}
				m.Separator()
				if m.Item("Paste").Shortcut(ui.Cmd, ui.KeyV).Disabled(len(f.Clip) == 0).Chosen() {
					a.fmPaste()
				}
			})

		// sort
		iconButton(c, "arrow-down", "Sort", "Sort").PopoverMenu(func(m *ui.Menu) {
			for _, col := range []struct{ id, label string }{
				{"name", "Name"}, {"kind", "Kind"}, {"size", "Size"}, {"modified", "Date Modified"},
			} {
				it := m.Item(col.label).ID("sort-" + col.id).Radio(f.Sort.Column == col.id)
				if it.Chosen() {
					a.fmSetSort(col.id)
				}
			}
			m.Separator()
			asc := m.Item("Ascending").ID("asc").Radio(!f.Sort.Descending)
			desc := m.Item("Descending").ID("desc").Radio(f.Sort.Descending)
			if asc.Chosen() {
				f.Sort.Descending = false
			}
			if desc.Chosen() {
				f.Sort.Descending = true
			}
		})

		// view
		viewIcon := "layout-grid"
		viewTip := "Show as icons"
		if f.Grid {
			viewIcon, viewTip = "list", "Show as list"
		}
		if iconButton(c, viewIcon, "View", viewTip).Clicked() {
			a.fmToggleGrid()
		}
		info := iconButton(c, "panel-right", "Details", "Show details")
		if f.Details {
			info.Background(p.AccentSoft)
		}
		if info.Clicked() {
			a.fmToggleDetails()
		}
		rail := iconButton(c, "panel-left", "Places", "Show places")
		if f.Rail {
			rail.Background(p.AccentSoft)
		}
		if rail.Clicked() {
			f.Rail = !f.Rail
		}

		// more
		iconButton(c, "ellipsis", "More", "More").
			PopoverMenu(func(m *ui.Menu) {
				if m.Item("Select All").Shortcut(ui.Cmd, ui.KeyA).Chosen() {
					a.fmSelectAll(t)
				}
				if m.Item("Refresh").Shortcut(ui.Cmd, ui.KeyR).Chosen() {
					a.fmReload(false)
				}
				m.Separator()
				if m.Item("Compress").Disabled(len(a.fmTargets(t)) == 0).Chosen() {
					a.fmCompress(a.fmTargets(t))
				}
				if m.Item("Copy").Shortcut(ui.Cmd, ui.KeyC).Disabled(len(a.fmTargets(t)) == 0).Chosen() {
					a.fmCopy()
				}
				if m.Item("Cut").Shortcut(ui.Cmd, ui.KeyX).Disabled(len(a.fmTargets(t)) == 0).Chosen() {
					a.fmCut()
				}
				if m.Item("Paste").Shortcut(ui.Cmd, ui.KeyV).Disabled(len(f.Clip) == 0).Chosen() {
					a.fmPaste()
				}
				m.Separator()
				if m.Item("Move to Trash").Shortcut(0, ui.KeyDelete).Disabled(len(a.fmTargets(t)) == 0).Danger().Chosen() {
					a.fmAskDelete(a.fmTargets(t))
				}
			})
		_ = tt
	})
}

// fmPathBar shows the folder as breadcrumbs, which a click walks to, and
// as a field to type a path into when the bar itself is clicked, as the
// web UI's path bar does.
func (a *app) fmPathBar(c *ui.Context, p palette, t *fmTab) {
	f := a.fmState()
	tt := p.T
	if f.EditPath {
		in := ui.TextInput(c, &f.PathDraft).Width(420).Font("monospace").FontSize(11).AutoFocus()
		if in.Submitted() {
			node, pth := fmParseNodePath(f.PathDraft, t.Node)
			f.EditPath = false
			if node != t.Node {
				a.fmSwitchNodeAt(node, pth)
			} else {
				a.fmGo(node, pth)
			}
		}
		if c.Shortcut(0, ui.KeyEscape) {
			f.EditPath = false
		}
		return
	}
	bar := ui.Row(c).Gap(2).AlignItems(ui.Center).Padding(4, 8).Radius(7).
		Background(p.Code).Border(1, p.CodeBorder).Cursor(ui.CursorText)
	bar.Focusable()
	if bar.Hovered() {
		bar.Background(p.Hover)
	}
	segs := fmSegments(t.Cwd)
	bar.Children(func() {
		ui.Text(c, t.Node+":").Font("monospace").FontSize(11).TextColor(tt.TextMuted)
		cur := ""
		for i, s := range segs {
			if s.Path != "" {
				cur = s.Path
			}
			if i > 0 {
				ui.Icon(c, icons.Get("chevron-right")).FontSize(11).TextColor(tt.TextMuted)
			}
			last := i == len(segs)-1
			txt := ui.Text(c, s.Label).FontSize(12).SingleLine()
			if last {
				txt.Bold()
			} else {
				txt.TextColor(tt.TextMuted)
			}
			txt.Focusable()
			if txt.Hovered() && !last {
				txt.TextColor(tt.Accent).Underline()
			}
			target := cur
			// A folder above takes files dropped on it.
			if i < len(segs)-1 {
				if d, over := ui.DragOver[fmDrag](txt); over && len(d.Paths) > 0 {
					txt.TextColor(tt.Accent).Bold()
				}
				if d, ok := ui.Drop[fmDrag](txt); ok {
					a.fmMoveInto(d.Node, d.Paths, t.Node, target)
				}
				if txt.Clicked() {
					a.fmGo(t.Node, target)
					return
				}
			}
		}
	})
	if bar.Clicked() {
		f.EditPath = true
		f.PathDraft = t.Node + ":" + t.Cwd
	}
}

type fmSegment struct {
	Label string
	Path  string
}

// fmSegments breaks a path into the pieces the breadcrumb shows.
func fmSegments(pth string) []fmSegment {
	base := "/"
	rest := pth
	switch {
	case pth == "~":
		return []fmSegment{{Label: "Home", Path: "~"}}
	case strings.HasPrefix(pth, "~/"):
		base, rest = "~", strings.TrimPrefix(pth, "~/")
	}
	out := []fmSegment{{Label: "Home", Path: base}}
	if base == "/" {
		out = []fmSegment{{Label: "/", Path: "/"}}
	}
	cur := base
	for _, part := range strings.Split(rest, "/") {
		if part == "" {
			continue
		}
		if cur == "/" {
			cur = "/" + part
		} else if cur == "~" {
			cur = "~/" + part
		} else {
			cur += "/" + part
		}
		out = append(out, fmSegment{Label: part, Path: cur})
	}
	return out
}

// fmParseNodePath reads "nodeId:path" from the path field, or a plain path.
func fmParseNodePath(v, node string) (string, string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return node, "/"
	}
	if i := strings.IndexByte(v, ':'); i > 1 {
		n, p := v[:i], v[i+1:]
		if p == "" {
			p = "/"
		}
		return n, p
	}
	return node, v
}

// ---------- tabs ----------

func (a *app) fmTabStrip(c *ui.Context, p palette) {
	f := a.fmState()
	tt := p.T
	ui.Row(c).Padding(6, 10).Gap(4).AlignItems(ui.Center).Background(p.Sidebar).
		BorderWidth(0, 0, 1, 0).BorderColor(p.SidebarLine).Children(func() {
		for i, t := range f.Tabs {
			i, t := i, t
			active := i == f.At
			tab := ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(4, 8).Radius(6).Shrink(0)
			tab.Focusable()
			if active {
				tab.Background(p.Card)
			} else if tab.Hovered() {
				tab.Background(p.Hover)
			}
			tab.Children(func() {
				ui.Icon(c, icons.Get("folder")).FontSize(12).TextColor(tt.TextMuted)
				txt := ui.Text(c, fmTitle(t)).FontSize(11).SingleLine().MaxWidth(160)
				if active {
					txt.Bold()
				}
				if len(f.Tabs) > 1 {
					x := ui.Button(c, "").Label("Close tab").Tooltip("Close tab").
						Children(func() { ui.Icon(c, icons.Get("x")).FontSize(11) })
					if x.Clicked() {
						a.fmCloseTab(i)
					}
				}
			})
			if tab.Clicked() {
				a.fmSelectTab(i)
			}
		}
		if iconButton(c, "plus", "New tab", "New tab").Clicked() {
			a.fmNewTab()
		}
		ui.Spacer(c)
		ui.Textf(c, "%s", a.fmActive().Node).FontSize(10).TextColor(tt.TextMuted)
	})
}

// ---------- places ----------

func (a *app) fmRail(c *ui.Context, p palette, t *fmTab) {
	f := a.fmState()
	tt := p.T
	ui.Column(c).Width(196).FillHeight().Background(p.Sidebar).
		BorderWidth(0, 1, 0, 0).BorderColor(p.SidebarLine).Children(func() {
		ui.Scroll(c).Grow(1).Padding(8).Children(func() {
			ui.Column(c).Gap(1).Children(func() {
				railLabel(c, p, "Favorites")
				for _, pl := range []struct{ label, icon, pth string }{
					{"Home", "house", "~"},
					{"Desktop", "monitor", "~/Desktop"},
					{"Documents", "file-text", "~/Documents"},
					{"Downloads", "download", "~/Downloads"},
					{"Pictures", "image", "~/Pictures"},
				} {
					a.railItem(c, p, t, pl.label, pl.icon, pl.pth)
				}
				railLabel(c, p, "Locations")
				for _, pl := range []struct{ label, icon, pth string }{
					{"Root", "hard-drive", "/"},
					{"Temporary", "clock", "/tmp"},
					{"Data", "database", "/data"},
					{"Docker", "container", "/var/lib/docker"},
					{"Media", "layers", "/mnt"},
				} {
					a.railItem(c, p, t, pl.label, pl.icon, pl.pth)
				}
				railLabel(c, p, "Storage")
				for _, n := range a.nodes {
					a.railNode(c, p, t, n)
				}
				railLabel(c, p, "Other")
				row := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(5, 8).Radius(6)
				row.Focusable()
				if f.Trash {
					row.Background(p.AccentSoft)
				} else if row.Hovered() {
					row.Background(p.Hover)
				}
				row.Children(func() {
					ui.Icon(c, icons.Get("trash-2")).FontSize(14).TextColor(tt.TextMuted)
					ui.Text(c, "Trash").FontSize(12).Grow(1)
					if n := len(f.TrashItems); n > 0 {
						ui.Badge(c, fmt.Sprint(n))
					}
				})
				if row.Clicked() {
					a.fmOpenTrash()
				}
			})
		})
	})
}

func railLabel(c *ui.Context, p palette, s string) {
	ui.Text(c, strings.ToUpper(s)).FontSize(9).Bold().LetterSpacing(0.6).
		TextColor(p.T.TextMuted).Padding(8, 8, 4, 8)
}

func (a *app) railItem(c *ui.Context, p palette, t *fmTab, label, icon, pth string) {
	tt := p.T
	active := !a.fmState().Trash && t.Cwd == pth
	row := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(5, 8).Radius(6)
	row.Focusable()
	if active {
		row.Background(p.AccentSoft)
	} else if row.Hovered() {
		row.Background(p.Hover)
	}
	row.Children(func() {
		col := tt.TextMuted
		if active {
			col = tt.Accent
		}
		ui.Icon(c, icons.Get(icon)).FontSize(14).TextColor(col)
		txt := ui.Text(c, label).FontSize(12).Grow(1).SingleLine()
		if active {
			txt.Bold().TextColor(tt.Accent)
		}
	})
	// Files dropped on a place go there.
	if d, over := ui.DragOver[fmDrag](row); over && len(d.Paths) > 0 {
		row.Background(p.AccentSoft)
	}
	if d, ok := ui.Drop[fmDrag](row); ok {
		a.fmMoveInto(d.Node, d.Paths, t.Node, pth)
	}
	if row.Clicked() {
		a.fmGo(t.Node, pth)
	}
}

func (a *app) railNode(c *ui.Context, p palette, t *fmTab, n api.StorageNode) {
	tt := p.T
	active := !a.fmState().Trash && t.Node == n.ID
	row := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(5, 8).Radius(6)
	row.Focusable()
	if active {
		row.Background(p.AccentSoft)
	} else if row.Hovered() {
		row.Background(p.Hover)
	}
	row.Children(func() {
		icon := "hard-drive"
		if n.Type == "s3" {
			icon = "cloud"
		}
		col := tt.TextMuted
		if active {
			col = tt.Accent
		}
		ui.Icon(c, icons.Get(icon)).FontSize(14).TextColor(col)
		txt := ui.Text(c, n.Name).FontSize(12).Grow(1).SingleLine()
		if active {
			txt.Bold().TextColor(tt.Accent)
		}
	})
	if d, over := ui.DragOver[fmDrag](row); over && len(d.Paths) > 0 {
		row.Background(p.AccentSoft)
	}
	if d, ok := ui.Drop[fmDrag](row); ok {
		a.fmMoveInto(d.Node, d.Paths, n.ID, "/")
	}
	if row.Clicked() {
		a.fmSwitchNode(n.ID)
	}
}

// ---------- the listing ----------

// fmRowFiles returns the rows in view, with the row of a new item first
// when one is being named.
func (a *app) fmRows(t *fmTab) ([]api.FileInfo, bool) {
	shown := a.fmVisible(t)
	a.fmState().shown = shown
	return shown, a.fmState().Creating
}

func (a *app) fmBody(c *ui.Context, p palette, t *fmTab) {
	f := a.fmState()
	tt := p.T
	shown, creating := a.fmRows(t)
	n := len(shown)
	if creating {
		n++
	}

	ui.Column(c).Grow(1).Children(func() {
		// search banner
		if f.Deep && f.Query != "" {
			ui.Row(c).Gap(8).Padding(8, 14).AlignItems(ui.Center).Background(p.AccentSoft).Children(func() {
				ui.Icon(c, icons.Get("search")).FontSize(13).TextColor(tt.Accent)
				ui.Textf(c, "%s for %q in %s", fmPlural(len(f.Results), "result", "results"), f.Query, t.Cwd).
					FontSize(11).TextColor(tt.Accent).Grow(1).SingleLine()
				if ui.Button(c, "Clear").Clicked() {
					a.fmExitSearch()
				}
			})
		}
		if t.Err != "" {
			ui.Row(c).Gap(8).Padding(8, 14).AlignItems(ui.Center).Background(p.BadBg).Children(func() {
				ui.Icon(c, icons.Get("circle-alert")).FontSize(14).TextColor(tt.Danger)
				ui.Text(c, t.Err).FontSize(12).TextColor(tt.Danger).Grow(1)
				if ui.Button(c, "Retry").Clicked() {
					a.fmReload(false)
				}
			})
		}

		// the list, which takes the files dropped from this machine
		area := ui.Box(c).Grow(1).Children(func() {
			if f.Grid {
				a.fmGrid(c, p, t, shown, n, creating)
			} else {
				a.fmTable(c, p, t, shown, n, creating)
			}
			if n == 0 && !t.Loading {
				if f.Query != "" {
					emptyState(c, p, "search", "No matches",
						fmt.Sprintf("Nothing here matches %q.", f.Query))
				} else {
					emptyState(c, p, "folder-open", "This folder is empty",
						"Drag files here to upload them, or make a new folder.")
				}
			}
			// The blank part of the list has a menu of its own, as a desktop
			// file manager's: new items, uploads, refresh and paste.
		})
		a.fmBlankMenu(area, t)
		if files := area.DroppedFiles(); len(files) > 0 {
			a.fmUploadPaths(files)
		}
		if area.FileDragOver() {
			area.Background(p.AccentSoft)
			ui.Row(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().PassThrough().Children(func() {
				ui.Column(c).Gap(6).Center().Children(func() {
					ui.Icon(c, icons.Get("upload")).FontSize(28).TextColor(tt.Accent)
					ui.Text(c, "Drop to upload").FontSize(13).Bold().TextColor(tt.Accent)
				})
			})
		}
		if t.Loading {
			ui.Row(c).Gap(8).Padding(12, 14).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Size(14, 14).TextColor(tt.TextMuted)
				ui.Text(c, "Loading…").FontSize(12).TextColor(tt.TextMuted)
			})
		}
		a.fmKeys(c, t)
	})
}

// fmBlankMenu gives the empty part of the listing the menu a desktop file
// manager's empty part has: new items, uploads, an offline download,
// refresh, and paste.
func (a *app) fmBlankMenu(area ui.Element, t *fmTab) {
	f := a.fmState()
	area.ContextMenu(func(m *ui.Menu) {
		if m.Item("New Folder").Shortcut(ui.Cmd|ui.Shift, ui.KeyN).Chosen() {
			a.fmNew("folder")
		}
		if m.Item("New File").Shortcut(ui.Cmd|ui.Shift, ui.KeyF).Chosen() {
			a.fmNew("file")
		}
		m.Separator()
		if m.Item("Upload File…").Shortcut(ui.Cmd, ui.KeyU).Chosen() {
			a.fmPickUpload()
		}
		if m.Item("Upload Folder…").Chosen() {
			a.fmPickUploadFolder()
		}
		if m.Item("Download from URL…").Chosen() {
			a.fmOpenOffline(t)
		}
		m.Separator()
		if m.Item("Refresh").Shortcut(ui.Cmd, ui.KeyR).Chosen() {
			a.fmReload(false)
		}
		if len(f.Clip) > 0 {
			m.Separator()
			label := fmt.Sprintf("Paste %s", fmCount(len(f.Clip)))
			if m.Item(label).Shortcut(ui.Cmd, ui.KeyV).Chosen() {
				a.fmPaste()
			}
		}
	})
}

// fmTable draws the list view: a table of name, kind, size and date, with
// resizable, sortable columns.
func (a *app) fmTable(c *ui.Context, p palette, t *fmTab, shown []api.FileInfo, n int, creating bool) {
	f := a.fmState()
	cols := []ui.TableColumn{
		{Title: "Name", ID: "name", Sortable: true, MinWidth: 180},
		{Title: "Kind", ID: "kind", Width: 110, Sortable: true},
		{Title: "Size", ID: "size", Width: 84, Align: ui.End, Sortable: true},
		{Title: "Date Modified", ID: "modified", Width: 140, Sortable: true},
	}
	t.List.Key = func(i int) any {
		if f, ok := a.fmRowFile(t, shown, i, creating); ok {
			return f.Path
		}
		return "\x00new"
	}
	t.List.Label = func(i int) string {
		if f, ok := a.fmRowFile(t, shown, i, creating); ok {
			return f.Name
		}
		return "New item"
	}
	t.List.Selected = &t.Sel
	t.List.Selection = &t.Chosen
	t.List.Sort = &f.Sort
	t.List.Columns = f.Cols
	t.List.RoundRows = true
	t.List.MenuKeepsSelection = true
	t.List.DragRows = func(rows []int) any {
		var paths []string
		for _, r := range rows {
			if fi, ok := a.fmRowFile(t, shown, r, creating); ok && !fi.IsDir {
				paths = append(paths, fi.Path)
			} else if ok {
				paths = append(paths, fi.Path)
			}
		}
		if len(paths) == 0 {
			return nil
		}
		return fmDrag{Node: t.Node, Paths: paths}
	}
	t.List.EndReached = func(int) { a.fmLoadMore() }
	t.List.NearEnd = 40
	t.List.CellMenu = func(m *ui.Menu, row, col int) {
		if fi, ok := a.fmRowFile(t, shown, row, creating); ok {
			a.fmFileMenu(m, t, fi)
		}
	}
	if ui.Table(c, &t.List, cols, n, func(row, col int) {
		if creating && row == 0 {
			if col == 0 {
				a.fmNewItemCell(c, p)
			}
			return
		}
		fi, ok := a.fmRowFile(t, shown, row, creating)
		if !ok {
			return
		}
		a.fmTableCell(c, p, t, fi, col)
	}).Grow(1).Submitted() {
		if fi, ok := a.fmRowFile(t, shown, t.Sel, creating); ok {
			a.fmOpen(fi)
		}
	}
	if f.Sort.Column != "" {
		a.fmRememberSort()
	}
}

// fmRowFile maps a row to its file, past the new item's row.
func (a *app) fmRowFile(t *fmTab, shown []api.FileInfo, i int, creating bool) (api.FileInfo, bool) {
	if creating {
		if i == 0 {
			return api.FileInfo{}, false
		}
		i--
	}
	if i < 0 || i >= len(shown) {
		return api.FileInfo{}, false
	}
	return shown[i], true
}

// fmTableCell draws one cell of a row.
func (a *app) fmTableCell(c *ui.Context, p palette, t *fmTab, fi api.FileInfo, col int) {
	f := a.fmState()
	tt := p.T
	// A chosen row is the accent with AccentText on it, as the list paints
	// it, so what the cells color themselves must go with that too: the
	// muted grey would nearly vanish on the accent, as would the icon's
	// kind color.
	chosen := t.Chosen.Has(fi.Path)
	muted := tt.TextMuted
	iconColor := fmIconColor(tt, fi)
	if chosen {
		muted = fmOnSelection(tt, 0.78)
		iconColor = fmOnSelection(tt, 0.92)
	}
	switch col {
	case 0:
		if f.RenamePath == fi.Path {
			in := ui.TextInput(c, &f.RenameName).FontSize(12).Grow(1)
			in.AutoFocus()
			if in.Submitted() {
				a.fmCommitRename()
			} else if c.Shortcut(0, ui.KeyEscape) {
				a.fmCancelRename()
			}
			return
		}
		cell := ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0)
		cell.Children(func() {
			ui.Icon(c, icons.Get(a.fmIcon(fi))).FontSize(15).TextColor(iconColor)
			ui.Text(c, fi.Name).FontSize(12).SingleLine().Grow(1)
		})
		a.fmDropTarget(cell, p, t, fi)
	case 1:
		ui.Text(c, fmKind(fi)).FontSize(11).TextColor(muted).SingleLine()
	case 2:
		ui.Text(c, a.fmSizeText(t, fi)).FontSize(11).TextColor(muted).SingleLine()
	case 3:
		ui.Text(c, fmTime(fi.ModifiedTime)).FontSize(11).TextColor(muted).SingleLine()
	}
}

// fmOnSelection returns text on a chosen row: the accent's own text color,
// dimmed by a, so that secondary cells read as secondary on the accent.
func fmOnSelection(tt *ui.Theme, a float32) ui.Color {
	return tt.AccentText.Alpha(a)
}

// fmDropTarget makes a cell of a folder take files dragged onto it, and
// shows the folder as it would.
func (a *app) fmDropTarget(cell ui.Element, p palette, t *fmTab, fi api.FileInfo) {
	if !fi.IsDir {
		return
	}
	if d, over := ui.DragOver[fmDrag](cell); over && len(d.Paths) > 0 {
		cell.Background(p.AccentSoft).Radius(6)
	}
	if d, ok := ui.Drop[fmDrag](cell); ok {
		a.fmMoveInto(d.Node, d.Paths, t.Node, fi.Path)
	}
}

// fmGrid draws the icon view.
func (a *app) fmGrid(c *ui.Context, p palette, t *fmTab, shown []api.FileInfo, n int, creating bool) {
	f := a.fmState()
	tt := p.T
	t.Grid.Key = func(i int) any {
		if fi, ok := a.fmRowFile(t, shown, i, creating); ok {
			return fi.Path
		}
		return "\x00new"
	}
	t.Grid.Label = func(i int) string {
		if fi, ok := a.fmRowFile(t, shown, i, creating); ok {
			return fi.Name
		}
		return "New item"
	}
	t.Grid.Selected = &t.Sel
	t.Grid.Selection = &t.Chosen
	grid := ui.GridView(c, &t.Grid, n, 116, 116, func(i int) {
		if creating && i == 0 {
			a.fmNewItemCell(c, p)
			return
		}
		fi, ok := a.fmRowFile(t, shown, i, creating)
		if !ok {
			return
		}
		box := ui.Column(c).Grow(1).Gap(5).AlignItems(ui.Center).Justify(ui.Center).
			Padding(6).Radius(8)
		box.Children(func() {
			if f.RenamePath == fi.Path {
				ui.Icon(c, icons.Get(a.fmIcon(fi))).Size(34, 34).TextColor(fmIconColor(tt, fi))
				in := ui.TextInput(c, &f.RenameName).FontSize(11).FillWidth().AutoFocus()
				if in.Submitted() {
					a.fmCommitRename()
				} else if c.Shortcut(0, ui.KeyEscape) {
					a.fmCancelRename()
				}
				return
			}
			switch {
			case fi.IsDir:
				ui.Icon(c, icons.Get("folder")).Size(38, 38).TextColor(tt.Accent)
			case fmIsImage(fi) && a.fmThumb(fi, 96) != nil:
				ui.Box(c).Size(52, 52).Radius(6).Clip().Children(func() {
					ui.Image(c, a.fmThumb(fi, 96)).Fit(ui.Cover).Fill()
				})
			default:
				ui.Icon(c, icons.Get(a.fmIcon(fi))).Size(34, 34).TextColor(fmIconColor(tt, fi))
			}
			ui.Text(c, fi.Name).FontSize(11).MaxLines(2).TextAlign(ui.Center).SingleLine()
		})
		// The whole cell drags, and a folder takes what is dropped on it.
		if f.RenamePath != fi.Path {
			box.Drag(fmDrag{Node: t.Node, Paths: []string{fi.Path}})
			if box.Dragging() {
				box.Opacity(0.45)
			}
		}
		box.ContextMenu(func(m *ui.Menu) { a.fmFileMenu(m, t, fi) })
		a.fmDropTarget(box, p, t, fi)
	})
	if grid.Submitted() {
		if fi, ok := a.fmRowFile(t, shown, t.Sel, creating); ok {
			a.fmOpen(fi)
		}
	}
}

// fmNewItemCell draws the row or cell naming a new file or folder.
func (a *app) fmNewItemCell(c *ui.Context, p palette) {
	f := a.fmState()
	tt := p.T
	ui.Row(c).Gap(7).AlignItems(ui.Center).Padding(2, 4).Grow(1).Children(func() {
		icon := "file-plus"
		if f.CreateKind == "folder" {
			icon = "folder-plus"
		}
		ui.Icon(c, icons.Get(icon)).FontSize(15).TextColor(tt.Accent)
		in := ui.TextInput(c, &f.CreateName).FontSize(12).Grow(1)
		if f.CreateName == "" {
			if f.CreateKind == "folder" {
				in.Placeholder("New folder")
			} else {
				in.Placeholder("New file")
			}
		}
		if f.createFocus {
			in.AutoFocus()
			f.createFocus = false
		}
		if in.Submitted() {
			a.fmCommitCreate()
		} else if c.Shortcut(0, ui.KeyEscape) {
			a.fmCancelInline()
		}
	})
}

// fmIcon returns the icon of a file, chosen for what it is.
func (a *app) fmIcon(fi api.FileInfo) string {
	if fi.IsDir {
		return "folder"
	}
	if fi.IsSymlink {
		return "link-2"
	}
	return icons.FileIcon(fi.Name, fi.Extension)
}

func fmIconColor(tt *ui.Theme, fi api.FileInfo) ui.Color {
	switch {
	case fi.IsDir:
		return tt.Accent
	case fmIsImage(fi):
		return ui.Hex("#8b5cf6")
	case fmIsArchive(fi):
		return ui.Hex("#d97706")
	case fmIsMedia(fi):
		return ui.Hex("#ec4899")
	}
	return tt.TextMuted
}

// fmSizeText shows a file's size, or a folder's once the server measured
// it.
func (a *app) fmSizeText(t *fmTab, fi api.FileInfo) string {
	if !fi.IsDir {
		return humanSize(fi.Size)
	}
	if d, ok := a.fmState().Sizes[fi.Path]; ok {
		if d.Size < 0 {
			return "…"
		}
		return humanSize(d.Size)
	}
	if fi.ItemCount != nil {
		return fmPlural(*fi.ItemCount, "item", "items")
	}
	return "—"
}

// ---------- the file menu ----------

// fmFileMenu builds the menu of a file, as a right-click or the "…" of a
// row opens it.
func (a *app) fmFileMenu(m *ui.Menu, t *fmTab, fi api.FileInfo) {
	f := a.fmState()
	sel := a.fmTargets(t)
	if len(sel) == 0 {
		sel = []api.FileInfo{fi}
	}
	many := len(sel) > 1

	if m.Item("Open").ID("open").Chosen() {
		a.fmOpen(fi)
	}
	if fi.IsDir {
		if m.Item("Open in New Tab").ID("open-tab").Chosen() {
			a.fmNewTab()
			a.fmGo(t.Node, fi.Path)
		}
		if m.Item("Open in New Window").ID("open-window").Chosen() {
			w := a.deskOpen("files")
			if w != nil && w.fm != nil {
				a.withFM(w.fm, func() { a.fmGo(t.Node, fi.Path) })
			}
		}
	} else {
		m.Submenu("Open With", func(s *ui.Menu) {
			if s.Item("Editor").Chosen() {
				a.openEditorAt(t.Node, fi)
			}
			if s.Item("Preview").Chosen() {
				a.openPreviewAt(t.Node, fi)
			}
			if fmIsMedia(fi) && s.Item("System Player").Chosen() {
				if u := a.downloadURLFor(t.Node, fi); u != "" {
					openExternal(u)
				}
			}
		})
	}
	if !fi.IsDir && fmIsText(fi) {
		if m.Item("Open in Editor").ID("edit").Chosen() {
			a.openEditorFor(fi)
		}
	}
	if !fi.IsDir && fmIsArchive(fi) {
		if m.Item("Extract Here").ID("extract").Chosen() {
			a.fmExtract(fi, "")
		}
	}
	m.Separator()
	if m.Item("Copy").ID("copy").Shortcut(ui.Cmd, ui.KeyC).Chosen() {
		a.fmCopy()
	}
	if m.Item("Cut").ID("cut").Shortcut(ui.Cmd, ui.KeyX).Chosen() {
		a.fmCut()
	}
	if m.Item("Paste").ID("paste").Shortcut(ui.Cmd, ui.KeyV).Disabled(len(f.Clip) == 0).Chosen() {
		a.fmPaste()
	}
	if m.Item("Rename…").ID("rename").Shortcut(0, ui.KeyF2).Disabled(many).Chosen() {
		a.fmStartRename(fi)
	}
	if m.Item("Compress").ID("compress").Chosen() {
		a.fmCompress(sel)
	}
	if !fi.IsDir && !many {
		if m.Item("Download").ID("download").Shortcut(ui.Cmd, ui.KeyS).Chosen() {
			a.fmDownload(fi)
		}
	}
	if !many && !fi.IsDir {
		if m.Item("Copy Link").ID("copylink").Chosen() {
			a.fmCopyLink(t.Node, fi)
		}
		if m.Item("Share…").ID("share").Chosen() {
			a.fmOpenShare(t.Node, fi)
		}
	}
	if many {
		if m.Item(fmt.Sprintf("Download %d Files…", len(sel))).ID("download-many").Chosen() {
			a.fmDownloadMany(t.Node, sel)
		}
	}
	m.Separator()
	if m.Item("Get Info").ID("info").Chosen() {
		f.Details = true
		t.Chosen.Clear()
		t.Chosen.Add(fi.Path)
		if fi.IsDir {
			a.fmFolderSize(fi)
		}
	}
	m.Separator()
	label := "Move to Trash"
	if many {
		label = fmt.Sprintf("Move %d Items to Trash", len(sel))
	}
	if m.Item(label).ID("delete").Shortcut(0, ui.KeyDelete).Danger().Chosen() {
		a.fmAskDelete(sel)
	}
}

// ---------- details ----------

func (a *app) fmDetailsPanel(c *ui.Context, p palette, t *fmTab) {
	tt := p.T
	ui.Column(c).Width(268).FillHeight().Background(p.Sidebar).
		BorderWidth(0, 0, 0, 1).BorderColor(p.SidebarLine).Children(func() {
		ui.Scroll(c).Grow(1).Padding(14).Children(func() {
			ui.Column(c).Gap(10).Children(func() {
				ui.Text(c, "Details").FontSize(10).Bold().LetterSpacing(0.5).
					TextColor(tt.TextMuted)
				targets := a.fmTargets(t)
				switch len(targets) {
				case 0:
					ui.Text(c, "Select a file to see what it is.").
						FontSize(12).TextColor(tt.TextMuted).Balance()
					ui.Spacer(c)
					ui.Divider(c).Background(p.SidebarLine)
					ui.Text(c, t.Cwd).FontSize(11).TextColor(tt.TextMuted).SingleLine()
					ui.Text(c, fmPlural(len(a.fmState().shown), "item", "items")).FontSize(11).TextColor(tt.TextMuted)
				case 1:
					a.fmOneDetail(c, p, t, targets[0])
				default:
					a.fmManyDetails(c, p, t, targets)
				}
			})
		})
	})
}

func (a *app) fmOneDetail(c *ui.Context, p palette, t *fmTab, fi api.FileInfo) {
	tt := p.T
	ui.Column(c).Gap(8).Children(func() {
		// preview
		preview := ui.Box(c).FillWidth().Height(150).Radius(10).Background(p.Code).
			Border(1, p.CodeBorder).Clip()
		switch {
		case fmIsImage(fi) && a.fmThumb(fi, 260) != nil:
			preview.Children(func() {
				ui.Image(c, a.fmThumb(fi, 260)).Fit(ui.Contain).Fill()
			})
		default:
			preview.Center().Children(func() {
				ui.Icon(c, icons.Get(a.fmIcon(fi))).Size(52, 52).TextColor(fmIconColor(tt, fi))
			})
		}
		ui.Text(c, fi.Name).FontSize(13).Bold().Balance()
		kv := func(k, v string) {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, k).FontSize(11).TextColor(tt.TextMuted).Width(84)
				ui.Text(c, v).FontSize(11).Grow(1).SingleLine()
			})
		}
		kv("Kind", fmKind(fi))
		kv("Size", a.fmSizeText(t, fi))
		kv("Modified", fmTime(fi.ModifiedTime))
		if fi.IsSymlink {
			kv("Link to", fi.SymlinkTarget)
		}
		kv("Where", path.Dir(fi.Path))
		ui.Divider(c).Background(p.SidebarLine)
		ui.Column(c).Gap(6).Children(func() {
			if fi.IsDir {
				if ui.Button(c, "Open").FillWidth().Clicked() {
					a.fmOpen(fi)
				}
				if ui.Button(c, "Measure Size").FillWidth().Clicked() {
					delete(a.fmState().Sizes, fi.Path)
					a.fmFolderSize(fi)
				}
			} else {
				if ui.Button(c, "Open").FillWidth().Clicked() {
					a.fmOpen(fi)
				}
				if ui.Button(c, "Download").FillWidth().Clicked() {
					a.fmDownload(fi)
				}
			}
			if ui.Button(c, "Rename…").FillWidth().Clicked() {
				a.fmStartRename(fi)
			}
			if ui.Button(c, "Move to Trash").FillWidth().Clicked() {
				a.fmAskDelete([]api.FileInfo{fi})
			}
		})
	})
}

func (a *app) fmManyDetails(c *ui.Context, p palette, t *fmTab, list []api.FileInfo) {
	tt := p.T
	var total int64
	var dirs int
	for _, fi := range list {
		if fi.IsDir {
			dirs++
			continue
		}
		total += fi.Size
	}
	ui.Column(c).Gap(8).Children(func() {
		ui.Box(c).FillWidth().Height(120).Radius(10).Background(p.AccentSoft).Center().Children(func() {
			ui.Column(c).Gap(2).Center().Children(func() {
				ui.Textf(c, "%d", len(list)).FontSize(26).Bold().TextColor(tt.Accent)
				ui.Text(c, "items selected").FontSize(11).TextColor(tt.TextMuted)
			})
		})
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "Files").FontSize(11).TextColor(tt.TextMuted).Width(84)
			ui.Textf(c, "%d", len(list)-dirs).FontSize(11)
		})
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "Folders").FontSize(11).TextColor(tt.TextMuted).Width(84)
			ui.Textf(c, "%d", dirs).FontSize(11)
		})
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "Size").FontSize(11).TextColor(tt.TextMuted).Width(84)
			ui.Text(c, humanSize(total)).FontSize(11)
		})
		ui.Divider(c).Background(p.SidebarLine)
		ui.Column(c).Gap(6).Children(func() {
			if ui.Button(c, "Compress").FillWidth().Clicked() {
				a.fmCompress(list)
			}
			if ui.Button(c, "Copy").FillWidth().Clicked() {
				a.fmCopy()
			}
			if ui.Button(c, "Move to Trash").FillWidth().Clicked() {
				a.fmAskDelete(list)
			}
		})
	})
}

// ---------- status bar ----------

func (a *app) fmStatusBar(c *ui.Context, p palette, t *fmTab) {
	f := a.fmState()
	tt := p.T
	ui.Row(c).Padding(4, 12).Gap(10).AlignItems(ui.Center).Background(p.Card).
		BorderWidth(1, 0, 0, 0).BorderColor(p.SidebarLine).Children(func() {
		chosen := t.Chosen.Len()
		text := fmPlural(len(f.shown), "item", "items")
		if f.Trash {
			text = fmPlural(len(f.TrashItems), "item in Trash", "items in Trash")
			chosen = f.TrashChosen.Len()
		}
		ui.Text(c, text).FontSize(10).TextColor(tt.TextMuted)
		if chosen > 0 {
			ui.Textf(c, "%d selected", chosen).FontSize(10).TextColor(tt.Accent)
		}
		if t.LoadingMore {
			ui.Spinner(c).Size(10, 10).TextColor(tt.TextMuted)
		}
		if t.More && !t.LoadingMore {
			if ui.Button(c, "Load more").Clicked() {
				a.fmLoadMore()
			}
		}
		ui.Spacer(c)
		// uploads
		for _, u := range f.Uploads {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if u.Err != "" {
					ui.Icon(c, icons.Get("circle-alert")).FontSize(11).TextColor(tt.Danger)
					ui.Text(c, u.Name+" failed").FontSize(10).TextColor(tt.Danger)
					return
				}
				ui.Text(c, "Uploading "+u.Name).FontSize(10).TextColor(tt.TextMuted).MaxWidth(180).SingleLine()
				ui.Progress(c, float64(u.Done)/float64(max(u.Total, 1))).Width(80)
			})
		}
		ui.Text(c, a.hostLabel()).FontSize(10).TextColor(tt.TextMuted)
	})
}

// ---------- keys ----------

// fmKeys handles the keys of the file manager that the list and the grid
// leave: the clipboard, deleting, renaming and the shortcuts of a file
// manager.
func (a *app) fmKeys(c *ui.Context, t *fmTab) {
	f := a.fmState()
	cmd := ui.Cmd
	alt := ui.Alt
	_ = alt
	if f.RenamePath != "" || f.Creating || f.EditPath {
		return
	}
	sel := a.fmTargets(t)
	one := a.fmCurrent(t)

	switch {
	case c.Shortcut(cmd, ui.KeyC):
		a.fmCopy()
	case c.Shortcut(cmd, ui.KeyX):
		a.fmCut()
	case c.Shortcut(cmd, ui.KeyV):
		a.fmPaste()
	case c.Shortcut(0, ui.KeyDelete), c.Shortcut(cmd, ui.KeyBackspace):
		if len(sel) > 0 {
			a.fmAskDelete(sel)
		}
	case c.Shortcut(0, ui.KeyF2):
		if one != nil {
			a.fmStartRename(*one)
		}
	case c.Shortcut(cmd, ui.KeyN) && c.Modifiers()&ui.Shift != 0:
		a.fmNew("folder")
	case c.Shortcut(cmd, ui.KeyF) && c.Modifiers()&ui.Shift != 0:
		a.fmNew("file")
	case c.Shortcut(cmd|ui.Shift, ui.KeyN):
		a.fmNew("folder")
	case c.Shortcut(cmd|ui.Shift, ui.KeyF):
		a.fmNew("file")
	case c.Shortcut(cmd|ui.Shift, ui.KeyT):
		a.fmNewTab()
	case c.Shortcut(cmd, ui.KeyR):
		a.fmReload(false)
	case c.Shortcut(cmd, ui.KeyI):
		a.fmToggleDetails()
	case c.Shortcut(cmd, ui.KeyBracketLeft), c.Shortcut(alt, ui.KeyLeft):
		a.fmBack()
	case c.Shortcut(cmd, ui.KeyBracketRight), c.Shortcut(alt, ui.KeyRight):
		a.fmForward()
	case c.Shortcut(cmd, ui.KeyUp):
		a.fmUp()
	case c.Shortcut(cmd, ui.KeyS):
		if one != nil && !one.IsDir {
			a.fmDownload(*one)
		}
	case c.Shortcut(cmd, ui.KeyA):
		a.fmSelectAll(t)
	case c.Shortcut(0, ui.KeyEscape):
		if f.Query != "" || f.Deep {
			a.fmExitSearch()
		} else {
			t.Chosen.Clear()
			t.Sel = -1
		}
	case c.Shortcut(0, ui.KeySpace):
		if one != nil && !one.IsDir {
			a.fmQuickLook(c, t, *one)
		}
	}
}

// fmQuickLook opens a file the way its kind deserves, for Space.
func (a *app) fmQuickLook(c *ui.Context, t *fmTab, fi api.FileInfo) {
	if fmIsImage(fi) {
		a.openPreviewImage(fi)
		return
	}
	a.openEditorFor(fi)
}

// fmRememberSort saves the order a click on a header chose.
func (a *app) fmRememberSort() {
	f := a.fmState()
	pd := a.store.Get()
	if pd.FMSort == f.Sort.Column && pd.FMSortDesc == f.Sort.Descending {
		return
	}
	a.store.Update(func(pd *persisted) {
		pd.FMSort = f.Sort.Column
		pd.FMSortDesc = f.Sort.Descending
	})
}
