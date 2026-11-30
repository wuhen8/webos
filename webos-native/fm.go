package main

import (
	"path"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
)

// The file manager keeps one tab per place the user browses, each with its
// own history, listing, selection and scroll place, as a desktop file
// manager does.

// fmPlace is one place in a tab's history.
type fmPlace struct {
	Node string `json:"node"`
	Path string `json:"path"`
}

// fmTab is one tab: where it is, how it got there, what it shows.
type fmTab struct {
	Node string
	Cwd  string

	Hist []fmPlace
	At   int

	Files       []api.FileInfo
	Loading     bool
	LoadingMore bool
	More        bool
	Cursor      string
	Err         string

	Chosen ui.Selection[string]
	Sel    int

	List ui.ListState
	Grid ui.GridState

	// restore is where the listing was scrolled when the user left it, for
	// going back to a folder to find it as it was.
	restore float64
}

// fmUpload is one file on its way to the server.
type fmUpload struct {
	Name  string
	Dir   string
	Done  int64
	Total int64
	Err   string
}

// fmState is the whole file manager.
type fmState struct {
	Tabs []*fmTab
	At   int

	Grid    bool // icon view
	Details bool
	Rail    bool // places sidebar

	Sort ui.SortOrder
	Cols ui.TableLayout

	// search: Query filters the listing as it is typed; Deep searches the
	// folder below it with fs.search, and shows the results.
	Query     string
	Results   []api.FileInfo
	Deep      bool
	Searching bool
	seq       int

	// clipboard
	Clip     []api.FileInfo
	ClipNode string
	Cut      bool

	// inline new file or folder
	Creating    bool
	CreateKind  string
	CreateName  string
	createFocus bool

	// inline rename
	RenamePath string
	RenameName string
	RenameOld  string

	// the path bar, typed into
	EditPath  bool
	PathDraft string

	// trash
	Trash        bool
	TrashItems   []api.TrashItem
	TrashChosen  ui.Selection[string]
	TrashSel     int
	TrashList    ui.ListState
	TrashLoading bool

	// sizes of folders, from fs.stat_size
	Sizes map[string]api.DirSize

	// an encrypted archive asking for its password
	PwdOpen  bool
	PwdPath  string
	PwdLabel string
	PwdValue string
	PwdWrong bool

	Uploads []*fmUpload

	// what the frame shows, for the menus and keys to act on
	shown []api.FileInfo

	// watched tells which (node, path) the server pushes changes for.
	watched map[string]bool

	thumbs   map[string]*ui.Bitmap
	thumbing map[string]bool
	thumbN   int

	// inited tells that the saved view has been read into the state.
	inited bool
}

func (a *app) fmInitState(f *fmState) {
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

// fmActive returns the tab in view, making the first one if there is none.
func (a *app) fmActiveIn(f *fmState) *fmTab {
	if len(f.Tabs) == 0 {
		node := a.nodeID
		if node == "" {
			node = "local_1"
		}
		cwd := a.cwd
		if cwd == "" {
			cwd = "/"
		}
		f.Tabs = append(f.Tabs, newFMTab(node, cwd))
		f.At = 0
	}
	if f.At < 0 || f.At >= len(f.Tabs) {
		f.At = len(f.Tabs) - 1
	}
	return f.Tabs[f.At]
}

func newFMTab(node, cwd string) *fmTab {
	return &fmTab{
		Node: node,
		Cwd:  cwd,
		Hist: []fmPlace{{Node: node, Path: cwd}},
		At:   0,
		Sel:  -1,
	}
}

// fmTitle names a tab by the folder it shows.
func fmTitle(t *fmTab) string {
	base := path.Base(strings.TrimSuffix(t.Cwd, "/"))
	if base == "." || base == "/" || base == "" {
		return "Files"
	}
	return base
}

// ---------- navigation ----------

// fmGo moves the active tab to a place, adding it to the tab's history.
func (a *app) fmGo(node, p string) {
	t := a.fmActive()
	if p == "" {
		p = "/"
	}
	if node == "" {
		node = t.Node
	}
	if node == t.Node && p == t.Cwd {
		a.fmReload(false)
		return
	}
	// Truncate what the tab went forward to, as a browser does.
	if t.At >= 0 && t.At < len(t.Hist)-1 {
		t.Hist = t.Hist[:t.At+1]
	}
	t.Hist = append(t.Hist, fmPlace{Node: node, Path: p})
	t.At = len(t.Hist) - 1
	a.fmEnter(t, node, p)
}

// fmBack and fmForward walk a tab's history.
func (a *app) fmBack() {
	t := a.fmActive()
	if t.At <= 0 {
		return
	}
	t.At--
	h := t.Hist[t.At]
	a.fmEnter(t, h.Node, h.Path)
}

func (a *app) fmForward() {
	t := a.fmActive()
	if t.At >= len(t.Hist)-1 {
		return
	}
	t.At++
	h := t.Hist[t.At]
	a.fmEnter(t, h.Node, h.Path)
}

// fmUp goes to the folder holding the tab's.
func (a *app) fmUp() {
	t := a.fmActive()
	up := fmParent(t.Cwd)
	if up == t.Cwd {
		return
	}
	a.fmGo(t.Node, up)
}

// fmEnter puts a tab at a place: it forgets what it showed there before.
func (a *app) fmEnter(t *fmTab, node, p string) {
	if node != t.Node {
		// The scroll and the choice belong to the node they were in.
		t.Chosen.Clear()
		t.Sel = -1
	}
	t.Node, t.Cwd = node, p
	a.nodeID, a.cwd = node, p
	a.fmExitSearch()
	a.fmCancelInline()
	t.Chosen.Clear()
	t.Sel = -1
	t.List = ui.ListState{}
	t.Grid = ui.GridState{}
	t.Files = nil
	t.Cursor = ""
	t.More = false
	t.LoadingMore = false
	a.fmWatch()
	a.fmReload(false)
}

// fmParent returns the folder above a path, and the path itself at a root.
func fmParent(p string) string {
	if p == "" || p == "/" || p == "~" || p == "." {
		return p
	}
	up := path.Dir(p)
	if up == p {
		return p
	}
	if strings.HasPrefix(p, "~") && up == "." {
		return "~"
	}
	if up == "." {
		return "/"
	}
	return up
}

// fmCanBack and fmCanForward say whether the tab can walk its history.
func fmCanBack(t *fmTab) bool    { return t.At > 0 }
func fmCanForward(t *fmTab) bool { return t.At < len(t.Hist)-1 }

// ---------- listing ----------

// fmReload fetches the tab's folder. Silent keeps what is shown until the
// new listing arrives, for a refresh the user did not ask for.
func (a *app) fmReloadIn(f *fmState, silent bool) {
	t := a.fmActive()
	node, p := t.Node, t.Cwd
	if a.api == nil {
		return
	}
	if !silent {
		t.Loading = len(t.Files) == 0
		t.Err = ""
	}
	tab := t
	go func() {
		res, err := a.api.ListPaged(node, p, 400, "")
		a.win.Update(func() {
			if tab.Node != node || tab.Cwd != p {
				return // the tab went elsewhere meanwhile
			}
			tab.Loading = false
			if err != nil {
				tab.Err = api.ErrorMessage(err)
				return
			}
			tab.Err = ""
			tab.Files = res.Files
			tab.Cursor = res.NextCursor
			tab.More = res.HasMore
			a.fmPrune(tab)
		})
	}()
}

// fmLoadMore appends the next page of a long folder.
func (a *app) fmLoadMoreIn(f *fmState) {
	t := a.fmActive()
	if t.LoadingMore || !t.More || t.Cursor == "" || a.api == nil {
		return
	}
	node, p, cursor := t.Node, t.Cwd, t.Cursor
	t.LoadingMore = true
	tab := t
	go func() {
		res, err := a.api.ListPaged(node, p, 400, cursor)
		a.win.Update(func() {
			tab.LoadingMore = false
			if err != nil || tab.Node != node || tab.Cwd != p {
				return
			}
			seen := map[string]bool{}
			for _, f := range tab.Files {
				seen[f.Path] = true
			}
			for _, f := range res.Files {
				if !seen[f.Path] {
					tab.Files = append(tab.Files, f)
				}
			}
			tab.Cursor = res.NextCursor
			tab.More = res.HasMore
		})
	}()
}

// fmPrune drops from the choice the files that are gone.
func (a *app) fmPruneIn(f *fmState, t *fmTab) {
	if t.Chosen.Len() == 0 {
		return
	}
	live := make(map[string]bool, len(t.Files))
	for _, f := range t.Files {
		live[f.Path] = true
	}
	for p := range t.Chosen.All() {
		if !live[p] {
			t.Chosen.Remove(p)
		}
	}
}

// fmVisible returns the rows to show: the deep search's results, or the
// folder filtered by what was typed, sorted as the header asks.
func (a *app) fmVisibleIn(f *fmState, t *fmTab) []api.FileInfo {
	var list []api.FileInfo
	switch {
	case f.Deep && strings.TrimSpace(f.Query) != "":
		list = f.Results
	default:
		list = t.Files
		if q := strings.ToLower(strings.TrimSpace(f.Query)); q != "" {
			filtered := make([]api.FileInfo, 0, len(list))
			for _, it := range list {
				if strings.Contains(strings.ToLower(it.Name), q) {
					filtered = append(filtered, it)
				}
			}
			list = filtered
		}
	}
	out := append([]api.FileInfo(nil), list...)
	o := f.Sort
	if o.Column == "" {
		o.Column = "name"
	}
	sort.SliceStable(out, func(i, j int) bool { return fmBefore(out[i], out[j], o) })
	return out
}

// fmBefore orders two files as the sort asks, folders first as Finder and
// the web UI do.
func fmBefore(a, b api.FileInfo, o ui.SortOrder) bool {
	if a.IsDir != b.IsDir {
		return a.IsDir
	}
	var c int
	switch o.Column {
	case "size":
		c = cmpInt64(a.Size, b.Size)
	case "modified":
		c = cmpTime(a.ModifiedTime, b.ModifiedTime)
	case "kind":
		c = strings.Compare(strings.ToLower(fmKind(a)), strings.ToLower(fmKind(b)))
	default:
		c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	}
	if c == 0 && o.Column != "name" {
		c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	}
	if o.Descending {
		return c > 0
	}
	return c < 0
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpTime(a, b time.Time) int {
	switch {
	case a.Before(b):
		return -1
	case a.After(b):
		return 1
	}
	return 0
}

// fmKind names a file's kind, as the Kind column and the details show it.
func fmKind(f api.FileInfo) string {
	if f.IsDir {
		return "Folder"
	}
	if f.IsSymlink {
		return "Alias"
	}
	ext := strings.TrimPrefix(strings.ToLower(f.Extension), ".")
	if ext == "" {
		return "File"
	}
	return strings.ToUpper(ext) + " file"
}

// fmTime formats a modification time for the list.
func fmTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	now := time.Now()
	switch {
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("Jan 2 15:04")
	}
	return t.Format("2006-01-02")
}

// ---------- the choice ----------

// fmTargets returns the files an action works on: those chosen, or the row
// the keys move from.
func (a *app) fmTargetsIn(f *fmState, t *fmTab) []api.FileInfo {
	shown := a.fmState().shown
	if t.Chosen.Len() > 0 {
		out := make([]api.FileInfo, 0, t.Chosen.Len())
		for _, f := range shown {
			if t.Chosen.Has(f.Path) {
				out = append(out, f)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if t.Sel >= 0 && t.Sel < len(shown) {
		return []api.FileInfo{shown[t.Sel]}
	}
	return nil
}

// fmCurrent returns the one file an action naming a file works on.
func (a *app) fmCurrentIn(f *fmState, t *fmTab) *api.FileInfo {
	list := a.fmTargetsIn(f, t)
	if len(list) != 1 {
		return nil
	}
	cur := list[0]
	return &cur
}

// fmChosenPaths returns the paths of the files chosen.
func fmPaths(list []api.FileInfo) []string {
	out := make([]string, len(list))
	for i, f := range list {
		out[i] = f.Path
	}
	return out
}

func (a *app) fmSelectAllIn(f *fmState, t *fmTab) {
	for _, f := range a.fmState().shown {
		t.Chosen.Add(f.Path)
	}
}

func (a *app) fmClearChoiceIn(f *fmState, t *fmTab) {
	t.Chosen.Clear()
	t.Sel = -1
}

// ---------- search ----------

func (a *app) fmExitSearchIn(f *fmState) {
	f.Query = ""
	f.Results = nil
	f.Deep = false
	f.Searching = false
	f.seq++
}

// fmDeepSearch looks through the folder below the tab for what was typed.
// The server's index answers first; when it has nothing (an index is built
// by a nightly job, so a fresh server has none), the folder is walked
// instead, so that a search finds what is really there, as the web UI's
// does once its index exists.
func (a *app) fmDeepSearchIn(f *fmState) {
	kw := strings.TrimSpace(f.Query)
	if kw == "" {
		f.Deep, f.Results = false, nil
		return
	}
	t := a.fmActive()
	node, p := t.Node, t.Cwd
	f.seq++
	seq := f.seq
	f.Searching = true
	go func() {
		res, err := a.api.Search(node, p, kw)
		if err == nil && len(res) == 0 {
			res = a.fmWalkSearch(node, p, kw)
		}
		a.win.Update(func() {
			if seq != f.seq {
				return
			}
			f.Searching = false
			if err != nil {
				f.Deep, f.Results = false, nil
				return
			}
			f.Deep, f.Results = true, res
		})
	}()
}

// fmWalkSearch finds files under root whose names hold kw, without the
// server's index: it lists each folder it meets, breadth first, within
// bounds that keep a search over a large home folder quick.
func (a *app) fmWalkSearch(node, root, kw string) []api.FileInfo {
	const (
		maxDepth  = 8
		maxDirs   = 400
		maxFiles  = 5000
		maxResult = 200
	)
	needle := strings.ToLower(kw)
	var out []api.FileInfo
	type queued struct {
		path  string
		depth int
	}
	queue := []queued{{root, 0}}
	dirs, files := 0, 0
	for len(queue) > 0 && dirs < maxDirs && files < maxFiles && len(out) < maxResult {
		q := queue[0]
		queue = queue[1:]
		dirs++
		list, err := a.api.List(node, q.path)
		if err != nil {
			continue
		}
		for _, fi := range list {
			files++
			if strings.Contains(strings.ToLower(fi.Name), needle) {
				out = append(out, fi)
				if len(out) >= maxResult {
					break
				}
			}
			if fi.IsDir && q.depth+1 <= maxDepth && !strings.HasPrefix(fi.Name, ".") {
				queue = append(queue, queued{fi.Path, q.depth + 1})
			}
		}
	}
	return out
}

// ---------- watching ----------

// fmWatch subscribes to the folder in view, so that what changes on the
// server shows here as it changes, as a desktop file manager shows a
// folder the terminal writes to.
func (a *app) fmWatchIn(f *fmState) {
	t := a.fmActive()
	if a.api == nil || !a.localNode(t.Node) {
		return
	}
	key := t.Node + ":" + t.Cwd
	if a.fmState().watched[key] {
		return
	}
	a.fmState().watched[key] = true
	_ = a.api.Watch(t.Node, t.Cwd)
}

// fmUnwatchAll stops every watch, as signing out does.
func (a *app) fmUnwatchAllIn(f *fmState) {
	if a.api == nil {
		return
	}
	for key := range a.fmState().watched {
		parts := strings.SplitN(key, ":", 2)
		if len(parts) == 2 {
			_ = a.api.Unwatch(parts[0], parts[1])
		}
		delete(a.fmState().watched, key)
	}
}

// localNode reports whether a node is the machine's own disk.
func (a *app) localNode(id string) bool {
	for _, n := range a.nodes {
		if n.ID == id {
			return n.Type == "" || n.Type == "local"
		}
	}
	return strings.HasPrefix(id, "local")
}

// ---------- helpers for the frame ----------

// fmThumb returns the thumbnail of an image, fetching it the first time.
// The frame that starts the fetch shows the file's icon instead.
func (a *app) fmThumbIn(fm *fmState, f api.FileInfo, side int) *ui.Bitmap {
	key := f.Path + "|" + f.ModifiedTime.String()
	if bm, ok := fm.thumbs[key]; ok {
		return bm
	}
	if fm.thumbing[key] || fm.thumbN >= 4 || !fmIsImage(f) {
		return nil
	}
	fm.thumbing[key] = true
	fm.thumbN++
	go func() {
		var bm *ui.Bitmap
		if data, err := a.fetchFileAt(a.fmActive().Node, f); err == nil {
			bm, _ = ui.DecodeBitmapScaled(data, side*2)
		}
		a.win.Update(func() {
			fm.thumbN--
			delete(fm.thumbing, key)
			if bm != nil {
				fm.thumbs[key] = bm
			}
		})
	}()
	return nil
}

func fmIsImage(f api.FileInfo) bool {
	switch strings.ToLower(strings.TrimPrefix(f.Extension, ".")) {
	case "png", "jpg", "jpeg", "gif", "webp", "bmp", "ico":
		return true
	}
	return false
}

func fmIsArchive(f api.FileInfo) bool {
	switch strings.ToLower(strings.TrimPrefix(f.Extension, ".")) {
	case "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar":
		return true
	}
	return false
}

func fmIsMedia(f api.FileInfo) bool {
	switch strings.ToLower(strings.TrimPrefix(f.Extension, ".")) {
	case "mp3", "wav", "flac", "ogg", "m4a", "aac",
		"mp4", "mkv", "avi", "mov", "webm":
		return true
	}
	return false
}

// fmIsText reports whether a file opens in the client's editor.
func fmIsText(f api.FileInfo) bool {
	if f.IsDir || fmIsImage(f) || fmIsMedia(f) || fmIsArchive(f) {
		return false
	}
	return true
}

// ---------- the file manager state the frame draws ----------
//
// The functions below act on the file manager the caller is working with:
// the one of the window being drawn (a.curFM), or the focused one, as
// fmState says. A file manager window draws its own by calling the In
// forms with its state.

func (a *app) fmInit()                        { a.fmInitState(a.fmState()) }
func (a *app) fmActive() *fmTab               { return a.fmActiveIn(a.fmState()) }
func (a *app) fmReload(silent bool)           { a.fmReloadIn(a.fmState(), silent) }
func (a *app) fmPrune(t *fmTab)               { a.fmPruneIn(a.fmState(), t) }
func (a *app) fmVisible(t *fmTab) []api.FileInfo { return a.fmVisibleIn(a.fmState(), t) }
func (a *app) fmTargets(t *fmTab) []api.FileInfo { return a.fmTargetsIn(a.fmState(), t) }
func (a *app) fmCurrent(t *fmTab) *api.FileInfo  { return a.fmCurrentIn(a.fmState(), t) }
func (a *app) fmSelectAll(t *fmTab)           { a.fmSelectAllIn(a.fmState(), t) }
func (a *app) fmClearChoice(t *fmTab)         { a.fmClearChoiceIn(a.fmState(), t) }
func (a *app) fmExitSearch()                  { a.fmExitSearchIn(a.fmState()) }
func (a *app) fmDeepSearch()                  { a.fmDeepSearchIn(a.fmState()) }
func (a *app) fmWatch()                       { a.fmWatchIn(a.fmState()) }
func (a *app) fmUnwatchAll()                  { a.fmUnwatchAllIn(a.fmState()) }
func (a *app) fmLoadMore()                    { a.fmLoadMoreIn(a.fmState()) }
func (a *app) fmThumb(f api.FileInfo, side int) *ui.Bitmap {
	return a.fmThumbIn(a.fmState(), f, side)
}
