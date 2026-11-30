package main

import (
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

// The desktop's contents: the icons of the server's ~/Desktop folder, which
// the user moves, selects, renames, opens and drops onto each other as on a
// desktop's own, and the widgets: a clock, the weather and the system's
// monitor.

const (
	deskPad  float32 = 20
	deskCell float32 = 90
	deskStep float32 = 106
)

// deskWidget is one widget on the desktop.
type deskWidget struct {
	ID string
	X  float32
	Y  float32
	W  float32
	H  float32
}

// deskWidgetDef gives a widget's size limits and its default size.
type deskWidgetDef struct {
	ID             string
	Name           string
	W, H           float32
	MinW, MinH     float32
	MaxW, MaxH     float32
	SmallW, SmallH float32
	LargeW, LargeH float32
}

var deskWidgetDefs = []deskWidgetDef{
	{"clock", "Clock", 280, 140, 200, 100, 400, 200, 200, 100, 400, 200},
	{"weather", "Weather", 200, 220, 180, 200, 300, 300, 180, 200, 300, 300},
	{"monitor", "System monitor", 240, 180, 200, 160, 400, 300, 200, 160, 400, 300},
}

func deskWidgetDefOf(id string) deskWidgetDef {
	for _, d := range deskWidgetDefs {
		if d.ID == id {
			return d
		}
	}
	return deskWidgetDefs[0]
}

// ---------- state ----------

// deskIconsInit loads the desktop's icons and widgets, once.
func (a *app) deskIconsInit() {
	if a.deskLoaded || a.deskLoading || a.api == nil {
		return
	}
	a.deskLoading = true
	if a.deskPos == nil {
		a.deskPos = map[string][2]float32{}
		for k, v := range a.store.Get().DeskIcons {
			a.deskPos[k] = v
		}
	}
	a.deskWidgetInit()
	a.deskLoadIcons(false)
	// The server pushes the folder's listing as it changes, as it does for
	// the file manager's own folder.
	if !a.deskWatchOn {
		a.deskWatchOn = true
		_ = a.api.Watch(a.deskNode(), "~/Desktop")
	}
}

// deskNode is the storage node the desktop shows: the machine's own disk.
func (a *app) deskNode() string {
	if a.nodeID != "" {
		return a.nodeID
	}
	for _, n := range a.nodes {
		if n.Type == "" || n.Type == "local" {
			return n.ID
		}
	}
	return "local_1"
}

// deskLoadIcons fetches ~/Desktop from the server.
func (a *app) deskLoadIcons(silent bool) {
	if a.api == nil {
		a.deskLoading = false
		return
	}
	node := a.deskNode()
	go func() {
		files, err := a.api.List(node, "~/Desktop")
		a.win.Update(func() {
			a.deskLoading = false
			a.deskLoaded = true
			if err != nil {
				// A server without the folder yet shows an empty desktop.
				if !silent {
					a.deskFiles = nil
				}
				return
			}
			a.deskFiles = files
			a.deskPruneSel()
		})
	}()
}

// deskApplyWatch shows the folder's new listing when the server pushes it.
func (a *app) deskApplyWatch(node, p string, files []api.FileInfo) {
	if node != a.deskNode() || !isDeskPath(p) {
		return
	}
	a.deskFiles = files
	a.deskPruneSel()
}

func isDeskPath(p string) bool {
	p = strings.TrimSuffix(p, "/")
	return p == "~/Desktop" || strings.HasSuffix(p, "/Desktop")
}

// deskPruneSel drops what the selection holds and the folder no longer has.
func (a *app) deskPruneSel() {
	have := map[string]bool{}
	for _, f := range a.deskFiles {
		have[f.Path] = true
	}
	var gone []string
	for p := range a.deskSel.All() {
		if !have[p] {
			gone = append(gone, p)
		}
	}
	for _, p := range gone {
		a.deskSel.Remove(p)
	}
	if a.deskRenamePath != "" && !have[a.deskRenamePath] {
		a.deskRenamePath, a.deskRenameName = "", ""
	}
}

// deskAreaRect is where icons live: the desktop less the menu bar, the
// dock and the padding.
func (a *app) deskAreaRect() (x0, y0, x1, y1 float32) {
	w, h := a.desktopSize()
	return deskPad, topBarH + deskPad, w - deskPad - deskCell, h - dockH - deskPad - deskCell
}

// deskFreePos finds the first free cell, filling columns first, as the
// web desktop arranges its icons.
func (a *app) deskFreePos() (x, y float32) {
	_, y0, x1, y1 := a.deskAreaRect()
	rows := int((y1-y0)/deskStep) + 1
	cols := int((x1-deskPad)/deskStep) + 1
	for col := 0; col < cols; col++ {
		for row := 0; row < rows; row++ {
			cx := deskPad + float32(col)*deskStep
			cy := y0 + float32(row)*deskStep
			free := true
			for _, f := range a.deskFiles {
				if px, ok := a.deskPos[f.Path]; ok {
					if math.Abs(float64(px[0]-cx)) < 20 && math.Abs(float64(px[1]-cy)) < 20 {
						free = false
						break
					}
				}
			}
			if free {
				return cx, cy
			}
		}
	}
	return deskPad, y0
}

// deskIconAt returns where an icon is, giving a new one the first free
// cell.
func (a *app) deskIconAt(f api.FileInfo) (x, y float32) {
	if p, ok := a.deskPos[f.Path]; ok {
		return a.clampIcon(p[0], p[1])
	}
	x, y = a.deskFreePos()
	a.deskPos[f.Path] = [2]float32{x, y}
	return x, y
}

func (a *app) clampIcon(x, y float32) (float32, float32) {
	x0, y0, x1, y1 := a.deskAreaRect()
	return clampF(x, x0, x1), clampF(y, y0, y1)
}

// deskSavePos keeps the icons' places on the machine.
func (a *app) deskSavePos() {
	pos := make(map[string][2]float32, len(a.deskPos))
	for k, v := range a.deskPos {
		pos[k] = v
	}
	a.store.Update(func(pd *persisted) { pd.DeskIcons = pos })
}

// ---------- selection ----------

func (a *app) deskSelected() []api.FileInfo {
	var out []api.FileInfo
	for _, f := range a.deskFiles {
		if a.deskSel.Has(f.Path) {
			out = append(out, f)
		}
	}
	return out
}

func (a *app) deskSelectOnly(f api.FileInfo) {
	a.deskSel.Clear()
	a.deskSel.Add(f.Path)
}

func (a *app) deskSelectAllIcons() {
	a.deskSel.Clear()
	for _, f := range a.deskFiles {
		a.deskSel.Add(f.Path)
	}
}

// ---------- drawing ----------

// viewDeskIcons draws the desktop's blank layer, its icons and its
// widgets. It takes the place of the desktop's context menu, which the
// blank layer carries, and sits under the windows.
func (a *app) viewDeskIcons(c *ui.Context, p palette) {
	a.deskIconsInit()
	a.viewDeskBlank(c, p)
	a.viewDeskIconsLayer(c, p)
	a.viewDeskWidgets(c, p)
	a.viewDeskMarquee(c, p)
	a.deskKeys(c)
}

// viewDeskBlank is the empty desktop: its menu, the marquee that dragging
// on it draws, and a press that clears the choice.
func (a *app) viewDeskBlank(c *ui.Context, p palette) {
	blank := ui.Box(c).Absolute().Left(0).Top(topBarH).FillWidth().FillHeight().
		ZIndex(1).Focusable()
	blank.ContextMenu(func(m *ui.Menu) { a.deskMenu(m) })

	if blank.PressedInside() {
		px, py, _ := blank.PointerPosition()
		a.deskMarqueeOn = true
		a.deskMarqueeMoved = false
		a.deskMarqueeA = [2]float32{px, py}
		a.deskMarqueeB = a.deskMarqueeA
		a.deskOwnsKeys = true
	}
	if a.deskMarqueeOn {
		px, py, _ := blank.PointerPosition()
		a.deskMarqueeB = [2]float32{px, py}
		if dx := a.deskMarqueeB[0] - a.deskMarqueeA[0]; math.Abs(float64(dx)) > 4 || math.Abs(float64(a.deskMarqueeB[1]-a.deskMarqueeA[1])) > 4 {
			a.deskMarqueeMoved = true
		}
		if a.deskMarqueeMoved {
			a.deskMarqueeSelect()
		}
		if _, held := blank.PressedButton(); !held {
			a.deskMarqueeOn = false
		}
	}

	if blank.Clicked() {
		a.deskOwnsKeys = true
		if !a.deskMarqueeMoved {
			a.deskSel.Clear()
			a.deskCancelRename()
		}
		a.deskMarqueeMoved = false
	}
}

// deskMarqueeSelect chooses the icons the marquee touches.
func (a *app) deskMarqueeSelect() {
	x0 := min(a.deskMarqueeA[0], a.deskMarqueeB[0])
	y0 := min(a.deskMarqueeA[1], a.deskMarqueeB[1])
	x1 := max(a.deskMarqueeA[0], a.deskMarqueeB[0])
	y1 := max(a.deskMarqueeA[1], a.deskMarqueeB[1])
	a.deskSel.Clear()
	for _, f := range a.deskFiles {
		ix, iy := a.deskIconAt(f)
		// The marquee is in the blank layer's axes; icons in the
		// desktop's, below the menu bar.
		iy -= topBarH
		if ix < x1 && ix+deskCell > x0 && iy < y1 && iy+deskCell > y0 {
			a.deskSel.Add(f.Path)
		}
	}
}

// viewDeskMarquee draws the rectangle a drag on the empty desktop marks.
func (a *app) viewDeskMarquee(c *ui.Context, p palette) {
	if !a.deskMarqueeOn || !a.deskMarqueeMoved {
		return
	}
	x0 := min(a.deskMarqueeA[0], a.deskMarqueeB[0])
	y0 := min(a.deskMarqueeA[1], a.deskMarqueeB[1])
	x1 := max(a.deskMarqueeA[0], a.deskMarqueeB[0])
	y1 := max(a.deskMarqueeA[1], a.deskMarqueeB[1])
	ui.Box(c).Absolute().Left(x0).Top(topBarH+y0).Width(x1 - x0).Height(y1 - y0).
		Background(ui.RGBA(59, 130, 246, 0.18)).Border(1, ui.Hex("#3b82f6")).
		Radius(2).PassThrough().ZIndex(4)
}

// viewDeskIconsLayer draws the icons of the folder.
func (a *app) viewDeskIconsLayer(c *ui.Context, p palette) {
	for _, f := range a.deskFiles {
		a.deskIconCell(c, p, f)
	}
}

// deskIconCell draws one icon: its tile, its name, and the ways it is
// used.
func (a *app) deskIconCell(c *ui.Context, p palette, f api.FileInfo) {
	x, y := a.deskIconAt(f)
	chosen := a.deskSel.Has(f.Path)
	renaming := a.deskRenamePath == f.Path

	cell := ui.Box(c).Absolute().Left(x).Top(y).Size(deskCell, deskCell).
		ZIndex(2).Radius(12).Cursor(ui.CursorPointer).Label(f.Name).Tooltip(f.Name)
	if chosen {
		cell.Background(ui.RGBA(59, 130, 246, 0.12)).Border(2, ui.Hex("#3b82f6"))
	}
	cell.Children(func() {
		ui.Column(c).Fill().Gap(4).AlignItems(ui.Center).Justify(ui.Center).Padding(4).Children(func() {
			tile := ui.Box(c).Size(48, 48).Radius(12)
			if chosen {
				tile.Background(ui.RGBA(59, 130, 246, 0.25))
			} else if cell.Hovered() {
				tile.Background(ui.RGBA(255, 255, 255, 0.30))
			} else {
				tile.Background(ui.RGBA(255, 255, 255, 0.18))
			}
			tile.Center().Children(func() {
				switch {
				case f.IsDir:
					ui.Icon(c, icons.Get("folder")).Size(28, 28).TextColor(ui.Hex("#3b82f6"))
				case fmIsImage(f) && a.deskThumb(f) != nil:
					ui.Box(c).Size(40, 40).Radius(6).Clip().Children(func() {
						ui.Image(c, a.deskThumb(f)).Fit(ui.Cover).Fill()
					})
				default:
					ui.Icon(c, icons.Get(a.fmIcon(f))).Size(28, 28).TextColor(deskIconColor(f))
				}
			})

			if renaming {
				in := ui.TextInput(c, &a.deskRenameName).FontSize(11).Width(84).AutoFocus()
				if in.Submitted() {
					a.deskCommitRename()
				} else if c.Shortcut(0, ui.KeyEscape) {
					a.deskCancelRename()
				}
				return
			}
			pill := ui.Text(c, f.Name).FontSize(11).MaxLines(2).TextAlign(ui.Center).
				TextColor(ui.Hex("#ffffff")).TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, 0.4)).
				Padding(1, 5).Radius(4).MaxWidth(deskCell - 8)
			if chosen {
				pill.Background(ui.Hex("#3b82f6"))
			} else {
				pill.Background(ui.RGBA(0, 0, 0, 0.40))
			}
		})
	})

	// the ways the icon is used
	if !renaming {
		if dx, dy, ok := cell.Dragged(); ok {
			a.deskDragIcons(f, dx, dy)
			a.deskDragIconPath = f.Path
		}
		if _, _, ended := cell.DragEnded(); ended {
			a.deskDropIcons(f)
			a.deskSavePos()
			a.deskDragIconPath = ""
		}
		if cell.DoubleClicked() {
			a.deskOpenFile(f)
		} else if cell.Clicks() == 1 {
			mods := cell.ClickModifiers()
			a.deskOwnsKeys = true
			if mods&(ui.Shift|ui.Cmd) != 0 {
				if chosen {
					a.deskSel.Remove(f.Path)
				} else {
					a.deskSel.Add(f.Path)
				}
			} else {
				a.deskSelectOnly(f)
			}
		}
	}
	cell.ContextMenu(func(m *ui.Menu) {
		if !a.deskSel.Has(f.Path) {
			a.deskSelectOnly(f)
		}
		a.deskFileMenu(m, f)
	})
}

// deskIconColor is the color of an icon's glyph, by the file's kind.
func deskIconColor(f api.FileInfo) ui.Color {
	switch {
	case f.IsDir:
		return ui.Hex("#3b82f6")
	case fmIsImage(f):
		return ui.Hex("#8b5cf6")
	case fmIsArchive(f):
		return ui.Hex("#d97706")
	case fmIsMedia(f):
		return ui.Hex("#ec4899")
	}
	return ui.Hex("#e2e8f0")
}

// deskDragIcons moves the dragged icon, and the others chosen with it.
func (a *app) deskDragIcons(f api.FileInfo, dx, dy float32) {
	moving := []string{f.Path}
	if a.deskSel.Has(f.Path) && a.deskSel.Len() > 1 {
		moving = moving[:0]
		for _, g := range a.deskFiles {
			if a.deskSel.Has(g.Path) {
				moving = append(moving, g.Path)
			}
		}
	}
	for _, pth := range moving {
		p := a.deskPos[pth]
		p[0], p[1] = a.clampIcon(p[0]+dx, p[1]+dy)
		a.deskPos[pth] = p
	}
}

// deskDropIcons drops the dragged icon: onto a folder, it moves there.
func (a *app) deskDropIcons(f api.FileInfo) {
	x, y := a.deskIconAt(f)
	cx, cy := x+deskCell/2, y+deskCell/2
	for _, g := range a.deskFiles {
		if !g.IsDir || g.Path == f.Path {
			continue
		}
		gx, gy := a.deskIconAt(g)
		if cx >= gx && cx < gx+deskCell && cy >= gy && cy < gy+deskCell {
			paths := []string{f.Path}
			if a.deskSel.Has(f.Path) && a.deskSel.Len() > 1 {
				paths = paths[:0]
				for _, h := range a.deskFiles {
					if a.deskSel.Has(h.Path) && h.Path != g.Path {
						paths = append(paths, h.Path)
					}
				}
			}
			a.deskMove(paths, g.Path)
			return
		}
	}
}

// deskThumb returns an icon's picture, fetching it once.
func (a *app) deskThumb(f api.FileInfo) *ui.Bitmap {
	if !fmIsImage(f) {
		return nil
	}
	key := f.Path + "|" + f.ModifiedTime.String()
	if bm, ok := a.deskThumbs[key]; ok {
		return bm
	}
	if a.deskThumbing[key] || a.deskThumbN >= 4 {
		return nil
	}
	a.deskThumbing[key] = true
	a.deskThumbN++
	node := a.deskNode()
	go func() {
		var bm *ui.Bitmap
		if data, err := a.fetchFileAt(node, f); err == nil {
			bm, _ = ui.DecodeBitmapScaled(data, 96)
		}
		a.win.Update(func() {
			a.deskThumbN--
			delete(a.deskThumbing, key)
			if bm != nil {
				if a.deskThumbs == nil {
					a.deskThumbs = map[string]*ui.Bitmap{}
				}
				a.deskThumbs[key] = bm
			}
		})
	}()
	return nil
}

// ---------- the desktop's menu ----------

func (a *app) deskMenu(m *ui.Menu) {
	if m.Item("New Folder").Chosen() {
		a.deskNewDesktopFolder()
	}
	if m.Item("New File").Chosen() {
		a.deskNewDesktopFile()
	}
	m.Separator()
	if m.Item("Open Terminal").Chosen() {
		a.deskOpen("terminal")
	}
	if m.Item("Open Files").Chosen() {
		a.deskOpen("files")
	}
	m.Separator()
	if m.Item("Change Wallpaper…").Chosen() {
		a.deskOpen("settings")
	}
	if m.Item("Toggle Appearance").Chosen() {
		a.toggleTheme()
	}
	if m.Item("Clean Up").Chosen() {
		a.deskCleanUp()
	}
	label := "Hide Widgets"
	if !a.deskWidgetsShown() {
		label = "Show Widgets"
	}
	if m.Item(label).Chosen() {
		a.deskToggleWidgets()
	}
	if m.Item("Minimize All Windows").Chosen() {
		for _, w := range a.desk.wins {
			a.deskMinimize(w)
		}
	}
	m.Separator()
	if m.Item("Activity").Chosen() {
		a.deskOpen("tasks")
	}
	if m.Item("System").Chosen() {
		a.deskOpen("system")
	}
}

// deskCleanUp arranges the icons into the grid, in name order.
func (a *app) deskCleanUp() {
	files := append([]api.FileInfo{}, a.deskFiles...)
	sortFilesByName(files)
	_, y0, x1, y1 := a.deskAreaRect()
	rows := int((y1-y0)/deskStep) + 1
	cols := int((x1-deskPad)/deskStep) + 1
	i := 0
	for col := 0; col < cols && i < len(files); col++ {
		for row := 0; row < rows && i < len(files); row++ {
			x := deskPad + float32(col)*deskStep
			y := y0 + float32(row)*deskStep
			a.deskPos[files[i].Path] = [2]float32{x, y}
			i++
		}
	}
	a.deskSavePos()
}

func sortFilesByName(files []api.FileInfo) {
	for i := 1; i < len(files); i++ {
		for j := i; j > 0 && strings.ToLower(files[j].Name) < strings.ToLower(files[j-1].Name); j-- {
			files[j], files[j-1] = files[j-1], files[j]
		}
	}
}

// deskFileMenu builds the menu of a desktop icon.
func (a *app) deskFileMenu(m *ui.Menu, f api.FileInfo) {
	sel := a.deskSelected()
	if len(sel) == 0 {
		sel = []api.FileInfo{f}
	}
	many := len(sel) > 1

	if m.Item("Open").Chosen() {
		a.deskOpenFile(f)
	}
	if !f.IsDir && fmIsText(f) {
		if m.Item("Open in Editor").Chosen() {
			a.deskOpenEditor(f)
		}
	}
	if !f.IsDir && fmIsArchive(f) {
		if m.Item("Extract Here").Chosen() {
			a.deskExtract(f)
		}
	}
	m.Separator()
	if m.Item("Copy").Shortcut(ui.Cmd, ui.KeyC).Chosen() {
		a.deskCopy()
	}
	if m.Item("Cut").Shortcut(ui.Cmd, ui.KeyX).Chosen() {
		a.deskCut()
	}
	if m.Item("Paste").Shortcut(ui.Cmd, ui.KeyV).Disabled(len(a.deskClip) == 0).Chosen() {
		a.deskPaste()
	}
	if m.Item("Rename…").Shortcut(0, ui.KeyF2).Disabled(many).Chosen() {
		a.deskStartRename(f)
	}
	if m.Item("Compress").Chosen() {
		a.deskCompress(sel)
	}
	if !f.IsDir && !many {
		if m.Item("Download").Shortcut(ui.Cmd, ui.KeyS).Chosen() {
			a.deskDownload(f)
		}
	}
	m.Separator()
	if m.Item("Get Info").Chosen() {
		a.deskSelectOnly(f)
		if f.IsDir {
			a.deskOpenFilesAt(f.Path)
		} else {
			a.deskOpenFilesAt(path.Dir(f.Path))
		}
	}
	m.Separator()
	label := "Move to Trash"
	if many {
		label = fmt.Sprintf("Move %d Items to Trash", len(sel))
	}
	if m.Item(label).Shortcut(0, ui.KeyDelete).Danger().Chosen() {
		a.deskAskDelete(sel)
	}
}

// ---------- opening, renaming, deleting ----------

// deskOpenFile opens an icon as a desktop opens one: a folder in a file
// window, a picture as a picture, an archive where it is, a document in
// the editor.
func (a *app) deskOpenFile(f api.FileInfo) {
	switch {
	case f.IsDir:
		a.deskOpenFilesAt(f.Path)
	case fmIsImage(f):
		a.deskOpenPreview(f)
	case fmIsArchive(f):
		a.deskExtract(f)
	case fmIsMedia(f):
		if u := a.downloadURLFor(a.deskNode(), f); u != "" {
			openExternal(u)
		} else {
			a.notify("Cannot sign the download URL", "error")
		}
	default:
		a.deskOpenEditor(f)
	}
}

// deskOpenFilesAt opens a file manager window at a folder.
func (a *app) deskOpenFilesAt(folder string) {
	w := a.deskOpen("files")
	if w == nil || w.fm == nil {
		return
	}
	node := a.deskNode()
	a.withFM(w.fm, func() { a.fmGo(node, folder) })
}

func (a *app) deskOpenEditor(f api.FileInfo) {
	a.openEditorAt(a.deskNode(), f)
}

func (a *app) deskOpenPreview(f api.FileInfo) {
	a.openPreviewAt(a.deskNode(), f)
}

// deskStartRename begins renaming an icon in place.
func (a *app) deskStartRename(f api.FileInfo) {
	a.deskRenamePath = f.Path
	a.deskRenameName = f.Name
	a.deskSel.Clear()
	a.deskSel.Add(f.Path)
}

func (a *app) deskCancelRename() {
	a.deskRenamePath, a.deskRenameName = "", ""
}

// deskCommitRename renames the icon being edited.
func (a *app) deskCommitRename() {
	pth, name := a.deskRenamePath, strings.TrimSpace(a.deskRenameName)
	old := path.Base(pth)
	a.deskCancelRename()
	if pth == "" || name == "" || name == old {
		return
	}
	node, dir := a.deskNode(), path.Dir(pth)
	go func() {
		if err := a.api.Rename(node, dir, old, name); err != nil {
			a.notify("Rename failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.deskFiles = nil
			a.deskLoadIcons(true)
		})
	}()
}

// deskAskDelete confirms moving icons to the server's trash.
func (a *app) deskAskDelete(list []api.FileInfo) {
	if len(list) == 0 {
		return
	}
	msg := fmt.Sprintf("%q goes to the server's trash, and can be restored from there.", list[0].Name)
	if len(list) > 1 {
		msg = fmPlural(len(list), "item", "items") + " go to the server's trash, and can be restored from there."
	}
	a.confirm = confirmState{
		Open:    true,
		Title:   "Move to Trash",
		Message: msg,
		Action:  func() { a.deskDelete(list) },
	}
}

func (a *app) deskDelete(list []api.FileInfo) {
	if len(list) == 0 {
		return
	}
	node := a.deskNode()
	var paths []string
	for _, f := range list {
		paths = append(paths, f.Path)
	}
	go func() {
		if err := a.api.Delete(node, paths); err != nil {
			a.notify("Delete failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify(fmt.Sprintf("Moved %s to Trash", fmCount(len(paths))), "success")
			a.deskSel.Clear()
			a.deskLoadIcons(true)
			a.fmLoadTrashCount()
		})
	}()
}

// ---------- the clipboard ----------

func (a *app) deskCopy() {
	sel := a.deskSelected()
	if len(sel) == 0 {
		return
	}
	a.deskClip, a.deskClipCut = sel, false
	a.notify(fmt.Sprintf("Copied %s", fmCount(len(sel))), "info")
}

func (a *app) deskCut() {
	sel := a.deskSelected()
	if len(sel) == 0 {
		return
	}
	a.deskClip, a.deskClipCut = sel, true
	a.notify(fmt.Sprintf("Cut %s", fmCount(len(sel))), "info")
}

func (a *app) deskPaste() {
	if len(a.deskClip) == 0 {
		return
	}
	node, dest := a.deskNode(), "~/Desktop"
	paths := fmPaths(a.deskClip)
	cut := a.deskClipCut
	a.deskClip, a.deskClipCut = nil, false
	go func() {
		var err error
		if cut {
			err = a.api.Move(node, paths, dest, node)
		} else {
			err = a.api.Copy(node, paths, dest, node)
		}
		a.win.Update(func() {
			if err != nil {
				a.notify(api.ErrorMessage(err), "error")
				return
			}
			a.notify(fmt.Sprintf("Pasted %s", fmCount(len(paths))), "success")
			a.deskLoadIcons(true)
		})
	}()
}

// deskMove moves icons into a folder on the desktop.
func (a *app) deskMove(paths []string, dest string) {
	if len(paths) == 0 {
		return
	}
	node := a.deskNode()
	go func() {
		if err := a.api.Move(node, paths, dest, node); err != nil {
			a.notify(api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify(fmt.Sprintf("Moved %s", fmCount(len(paths))), "success")
			a.deskSel.Clear()
			a.deskLoadIcons(true)
		})
	}()
}

// deskExtract unpacks an archive into the desktop folder.
func (a *app) deskExtract(f api.FileInfo) {
	node, dir := a.deskNode(), "~/Desktop"
	go func() {
		if err := a.api.Extract(node, f.Path, dir, ""); err != nil {
			a.notify("Extract failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify("Extracting "+f.Name, "info")
			a.deskLoadIcons(true)
		})
	}()
}

// deskCompress makes an archive of the chosen icons.
func (a *app) deskCompress(list []api.FileInfo) {
	if len(list) == 0 {
		return
	}
	node := a.deskNode()
	name := "Archive.zip"
	if len(list) == 1 {
		base := strings.TrimSuffix(list[0].Name, path.Ext(list[0].Name))
		if base != "" {
			name = base + ".zip"
		}
	}
	paths := fmPaths(list)
	go func() {
		if err := a.api.Compress(node, paths, path.Join("~/Desktop", name)); err != nil {
			a.notify("Compress failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify("Created "+name, "success")
			a.deskLoadIcons(true)
		})
	}()
}

func (a *app) deskDownload(f api.FileInfo) {
	node := a.deskNode()
	a.fmDownloadAt(node, f)
}

// ---------- keys ----------

// deskKeys handles the keys of the desktop's own choice, when the desktop,
// rather than a window, has the user's attention.
func (a *app) deskKeys(c *ui.Context) {
	if !a.deskOwnsKeys || a.editorOpen || a.previewKind != "" || a.desk == nil {
		return
	}
	if a.deskRenamePath != "" {
		return
	}
	sel := a.deskSelected()
	one := len(sel) == 1
	cmd := ui.Cmd
	switch {
	case c.Shortcut(0, ui.KeyEscape):
		a.deskSel.Clear()
	case c.Shortcut(0, ui.KeySpace):
		if one {
			a.deskOpenFile(sel[0])
		}
	case c.Shortcut(0, ui.KeyEnter):
		if one {
			a.deskStartRename(sel[0])
		}
	case c.Shortcut(0, ui.KeyDelete), c.Shortcut(cmd, ui.KeyBackspace):
		if len(sel) > 0 {
			a.deskAskDelete(sel)
		}
	case c.Shortcut(cmd, ui.KeyA):
		a.deskSelectAllIcons()
	case c.Shortcut(cmd, ui.KeyC):
		a.deskCopy()
	case c.Shortcut(cmd, ui.KeyX):
		a.deskCut()
	case c.Shortcut(cmd, ui.KeyV):
		a.deskPaste()
	case c.Shortcut(0, ui.KeyF2):
		if one {
			a.deskStartRename(sel[0])
		}
	case c.Shortcut(0, ui.KeyF5):
		a.deskLoadIcons(false)
	}
}

// ---------- widgets ----------

func (a *app) deskWidgetsShown() bool {
	pd := a.store.Get()
	return pd.DeskWidgets == nil || *pd.DeskWidgets
}

func (a *app) deskToggleWidgets() {
	on := !a.deskWidgetsShown()
	a.store.Update(func(pd *persisted) { pd.DeskWidgets = &on })
}

// deskWidgetInit places the widgets, once: the clock and the weather in
// the top right corner, the monitor under them, as the web desktop does
// with a new one.
func (a *app) deskWidgetInit() {
	if a.deskWidgetsInited {
		return
	}
	a.deskWidgetsInited = true
	saved := a.store.Get().DeskWidgetPos
	w, _ := a.desktopSize()
	x := w - 320
	if x < deskPad {
		x = deskPad
	}
	y := topBarH + deskPad
	for _, d := range deskWidgetDefs {
		wg := deskWidget{ID: d.ID, X: x, Y: y, W: d.W, H: d.H}
		if r, ok := saved[d.ID]; ok {
			wg.X, wg.Y, wg.W, wg.H = r[0], r[1], r[2], r[3]
		}
		a.deskWidgets = append(a.deskWidgets, &wg)
		y += d.H + 16
	}
}

func (a *app) deskWidgetByID(id string) *deskWidget {
	for _, w := range a.deskWidgets {
		if w.ID == id {
			return w
		}
	}
	return nil
}

func (a *app) deskSaveWidgets() {
	pos := map[string][4]float32{}
	for _, w := range a.deskWidgets {
		pos[w.ID] = [4]float32{w.X, w.Y, w.W, w.H}
	}
	a.store.Update(func(pd *persisted) { pd.DeskWidgetPos = pos })
}

// viewDeskWidgets draws the widgets, when they are shown.
func (a *app) viewDeskWidgets(c *ui.Context, p palette) {
	if !a.deskWidgetsShown() {
		return
	}
	a.deskWidgetInit()
	for _, w := range a.deskWidgets {
		a.viewDeskWidget(c, p, w)
	}
	// the clock keeps ticking
	now := time.Now()
	c.After(time.Second - time.Duration(now.Nanosecond())*time.Nanosecond)
}

func (a *app) viewDeskWidget(c *ui.Context, p palette, w *deskWidget) {
	def := deskWidgetDefOf(w.ID)
	dark := p.T.Dark
	bg := ui.RGBA(255, 255, 255, 0.45)
	border := ui.RGBA(255, 255, 255, 0.55)
	if dark {
		bg = ui.RGBA(28, 28, 36, 0.55)
		border = ui.RGBA(255, 255, 255, 0.12)
	}
	box := ui.Box(c).Absolute().Left(w.X).Top(topBarH+w.Y).Width(w.W).Height(w.H).
		Radius(16).Background(bg).Border(1, border).
		Shadow(0, 8, 32, 0, ui.RGBA(31, 38, 135, 0.16)).
		ZIndex(3).Cursor(ui.CursorMove).Label(def.Name).Clip()

	box.Children(func() {
		ui.Column(c).Fill().Padding(14).Children(func() {
			switch w.ID {
			case "clock":
				a.viewClockWidget(c, p, w)
			case "weather":
				a.viewWeatherWidget(c, p, w)
			case "monitor":
				a.viewMonitorWidget(c, p, w)
			}
		})
	})

	if dx, dy, ok := box.Dragged(); ok {
		w.X += dx
		w.Y += dy
		a.clampWidget(w)
	}
	if _, _, ended := box.DragEnded(); ended {
		a.deskSaveWidgets()
	}

	// the handle that resizes it, at its bottom right
	handle := ui.Box(c).Absolute().Left(w.X+w.W-20).Top(topBarH+w.Y+w.H-20).Size(20, 20).
		ZIndex(4).Cursor(ui.CursorResizeNWSE)
	if box.Hovered() || handle.Hovered() {
		handle.Children(func() {
			ui.Box(c).Absolute().Right(4).Bottom(4).Size(10, 10).
				BorderWidth(0, 2, 2, 0).BorderColor(ui.RGBA(100, 116, 139, 0.7)).Radius(1)
		})
	}
	if dx, dy, ok := handle.Dragged(); ok {
		w.W = clampF(w.W+dx, def.MinW, def.MaxW)
		w.H = clampF(w.H+dy, def.MinH, def.MaxH)
	}
	if _, _, ended := handle.DragEnded(); ended {
		a.deskSaveWidgets()
	}

	box.ContextMenu(func(m *ui.Menu) {
		if m.Item("Small").Chosen() {
			w.W, w.H = max(def.MinW, def.SmallW), max(def.MinH, def.SmallH)
			a.deskSaveWidgets()
		}
		if m.Item("Medium").Chosen() {
			w.W, w.H = max(def.MinW, 320), max(def.MinH, 140)
			if w.ID == "monitor" {
				w.W, w.H = max(def.MinW, 320), max(def.MinH, 280)
			}
			if w.ID == "weather" {
				w.W, w.H = max(def.MinW, 260), max(def.MinH, 220)
			}
			w.W, w.H = min(w.W, def.MaxW), min(w.H, def.MaxH)
			a.deskSaveWidgets()
		}
		if m.Item("Large").Chosen() {
			w.W, w.H = max(def.MinW, 320), max(def.MinH, 280)
			if w.ID == "clock" {
				w.W, w.H = max(def.MinW, 400), max(def.MinH, 200)
			}
			w.W, w.H = min(w.W, def.MaxW), min(w.H, def.MaxH)
			a.deskSaveWidgets()
		}
		m.Separator()
		if m.Item("Remove Widget").Danger().Chosen() {
			on := false
			a.store.Update(func(pd *persisted) { pd.DeskWidgets = &on })
		}
	})
}

func (a *app) clampWidget(w *deskWidget) {
	sw, sh := a.desktopSize()
	w.X = clampF(w.X, 0, max(0, sw-w.W))
	w.Y = clampF(w.Y, 0, max(0, sh-dockH-w.H))
}

func widgetText(dark bool, muted bool) ui.Color {
	if dark {
		if muted {
			return ui.Hex("#b4b4c0")
		}
		return ui.Hex("#f1f5f9")
	}
	if muted {
		return ui.Hex("#475569")
	}
	return ui.Hex("#1e293b")
}

func (a *app) viewClockWidget(c *ui.Context, p palette, w *deskWidget) {
	now := time.Now()
	dark := p.T.Dark
	size := clampF(w.H*0.26, 22, 40)
	ui.Text(c, now.Format("15:04:05")).FontSize(size).TextColor(widgetText(dark, false)).
		SingleLine().FontWeight(300)
	ui.Text(c, now.Format("Monday, January 2")).FontSize(13).
		TextColor(widgetText(dark, true)).SingleLine()
	if w.H > 160 {
		ui.Text(c, now.Format("2006")).FontSize(13).TextColor(widgetText(dark, true)).SingleLine()
	}
}

func (a *app) viewWeatherWidget(c *ui.Context, p palette, w *deskWidget) {
	dark := p.T.Dark
	// The web desktop's weather is illustrative too: a day's values,
	// steady while the client runs.
	seed := int(time.Now().YearDay())
	temp := 15 + seed%15
	cond := []string{"Sunny", "Cloudy", "Rainy"}[seed%3]
	humidity := 40 + seed%40
	wind := 5 + seed%20
	icon := "sun"
	color := ui.Hex("#eab308")
	switch cond {
	case "Cloudy":
		icon, color = "cloud", ui.Hex("#94a3b8")
	case "Rainy":
		icon, color = "cloud", ui.Hex("#3b82f6")
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.Get(icon)).Size(36, 36).TextColor(color)
		ui.Textf(c, "%d°", temp).FontSize(30).TextColor(widgetText(dark, false)).FontWeight(300)
	})
	ui.Text(c, cond).FontSize(13).TextColor(widgetText(dark, true))
	ui.Spacer(c)
	ui.Row(c).Gap(12).Children(func() {
		ui.Textf(c, "💧 %d%%", humidity).FontSize(11).TextColor(widgetText(dark, true))
		ui.Textf(c, "🌬 %d km/h", wind).FontSize(11).TextColor(widgetText(dark, true))
	})
}

func (a *app) viewMonitorWidget(c *ui.Context, p palette, w *deskWidget) {
	dark := p.T.Dark
	cpu := getFloat(a.overview, "cpuUsage")
	mem := getFloat(getMap(a.overview, "memory"), "usagePercent")
	disk := 0.0
	if disks, ok := a.overview["disks"].([]any); ok {
		for _, d := range disks {
			dm, _ := d.(map[string]any)
			if dm == nil {
				continue
			}
			mp := getStr(dm, "mountPoint")
			if mp == "/" || disk == 0 {
				disk = getFloat(dm, "usePercent")
				if mp == "/" {
					break
				}
			}
		}
	}
	row := func(icon string, col ui.Color, label string, pct float64) {
		ui.Column(c).Gap(3).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Get(icon)).FontSize(13).TextColor(col)
				ui.Text(c, label).FontSize(11).TextColor(widgetText(dark, false)).Grow(1)
				ui.Textf(c, "%.1f%%", pct).FontSize(11).TextColor(widgetText(dark, false)).Font("monospace")
			})
			track := ui.Box(c).FillWidth().Height(6).Radius(3).Background(ui.RGBA(255, 255, 255, 0.18))
			if !dark {
				track.Background(ui.RGBA(0, 0, 0, 0.08))
			}
			track.Children(func() {
				frac := clampF(float32(pct/100), 0, 1)
				if frac > 0 {
					ui.Box(c).FillHeight().WidthPercent(frac * 100).Radius(3).Background(col)
				}
			})
		})
	}
	ui.Column(c).Gap(8).Children(func() {
		row("cpu", ui.Hex("#60a5fa"), "CPU", cpu)
		row("activity", ui.Hex("#4ade80"), "Memory", mem)
		row("hard-drive", ui.Hex("#a78bfa"), "Disk", disk)
	})
	ui.Spacer(c)
	rx, tx := a.netSpeeds()
	ui.Row(c).Gap(12).Padding(0, 0, 0, 0).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.Get("arrow-down")).FontSize(11).TextColor(ui.Hex("#22d3ee"))
			ui.Text(c, formatSpeed(rx)).FontSize(10).TextColor(widgetText(dark, true)).Font("monospace")
		})
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.Get("arrow-up")).FontSize(11).TextColor(ui.Hex("#fb923c"))
			ui.Text(c, formatSpeed(tx)).FontSize(10).TextColor(widgetText(dark, true)).Font("monospace")
		})
	})
}

// netSpeeds returns the network's rate, from the overview samples.
func (a *app) netSpeeds() (rx, tx float64) {
	var r, t float64
	if list, ok := a.overview["network"].([]any); ok {
		for _, n := range list {
			nm, _ := n.(map[string]any)
			if nm == nil {
				continue
			}
			r += getFloat(nm, "rxBytes")
			t += getFloat(nm, "txBytes")
		}
	}
	now := time.Now()
	if a.netAt.IsZero() || now.Sub(a.netAt) < 500*time.Millisecond {
		if a.netAt.IsZero() {
			a.netAt, a.netRx, a.netTx = now, r, t
		}
		return a.netRxRate, a.netTxRate
	}
	dt := now.Sub(a.netAt).Seconds()
	dr := math.Max(0, r-a.netRx)
	dtx := math.Max(0, t-a.netTx)
	a.netRxRate, a.netTxRate = dr/dt, dtx/dt
	a.netAt, a.netRx, a.netTx = now, r, t
	return a.netRxRate, a.netTxRate
}

// formatSpeed words a byte rate as the web desktop's widget does.
func formatSpeed(bps float64) string {
	switch {
	case bps >= 1<<30:
		return fmt.Sprintf("%.2f GB/s", bps/(1<<30))
	case bps >= 1<<20:
		return fmt.Sprintf("%.2f MB/s", bps/(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%.2f KB/s", bps/(1<<10))
	}
	return fmt.Sprintf("%.0f B/s", bps)
}
