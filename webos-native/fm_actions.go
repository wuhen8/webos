package main

import (
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/rpc"
)

// ---------- opening ----------

// fmOpen opens a file or folder as a desktop file manager does: a folder
// goes into the tab, a picture opens as a picture, a document in the
// editor, a video in the system's player.
func (a *app) fmOpen(f api.FileInfo) {
	t := a.fmActive()
	if f.IsDir {
		a.fmGo(t.Node, f.Path)
		return
	}
	switch {
	case fmIsImage(f):
		a.openPreviewImage(f)
	case fmIsArchive(f):
		a.fmExtract(f, "")
	case fmIsMedia(f):
		if u := a.downloadURLFor(t.Node, f); u != "" {
			openExternal(u)
		} else {
			a.notify("Cannot sign the download URL", "error")
		}
	default:
		a.openEditorFor(f)
	}
}

// openEditorFor shows a file in the editor.
func (a *app) openEditorFor(f api.FileInfo) {
	a.openEditorAt(a.fmActive().Node, f)
}

// openEditorAt shows a file on a node in the editor, for the parts of the
// app that are not a file window, as the desktop.
func (a *app) openEditorAt(node string, f api.FileInfo) {
	a.editorNode = node
	a.editorPath = f.Path
	a.editorTitle = f.Name
	a.editorErr = ""
	a.editorDirty = false
	a.editorText = ""
	a.editorOpen = true
	pth := f.Path
	go func() {
		text, err := a.api.Read(node, pth)
		a.win.Update(func() {
			if a.editorPath != pth || a.editorNode != node {
				return
			}
			if err != nil {
				a.editorErr = api.ErrorMessage(err)
				return
			}
			a.editorText = text
		})
	}()
}

// openPreviewImage shows a picture in a window over the list.
func (a *app) openPreviewImage(f api.FileInfo) {
	a.openPreviewAt(a.fmActive().Node, f)
}

// openPreviewAt shows a picture on a node as a picture.
func (a *app) openPreviewAt(node string, f api.FileInfo) {
	a.editorTitle = f.Name
	a.previewKind = "image"
	a.previewErr = ""
	a.previewImage = nil
	a.previewNode = node
	a.previewPath = f.Path
	go func() {
		data, err := a.fetchFileAt(node, f)
		if err != nil {
			a.win.Update(func() { a.previewErr = api.ErrorMessage(err) })
			return
		}
		bm, err := ui.DecodeBitmap(data)
		if err != nil {
			a.win.Update(func() { a.previewErr = "Cannot decode image: " + err.Error() })
			return
		}
		a.win.Update(func() { a.previewImage = bm })
	}()
}

// ---------- the clipboard ----------

func (a *app) fmCopy() {
	t := a.fmActive()
	list := a.fmTargets(t)
	if len(list) == 0 {
		return
	}
	a.fmState().Clip, a.fmState().ClipNode, a.fmState().Cut = list, t.Node, false
	a.notify(fmt.Sprintf("Copied %s", fmCount(len(list))), "info")
}

func (a *app) fmCut() {
	t := a.fmActive()
	list := a.fmTargets(t)
	if len(list) == 0 {
		return
	}
	a.fmState().Clip, a.fmState().ClipNode, a.fmState().Cut = list, t.Node, true
	a.notify(fmt.Sprintf("Cut %s", fmCount(len(list))), "info")
}

func (a *app) fmPaste() {
	f := a.fmState()
	if len(f.Clip) == 0 {
		return
	}
	t := a.fmActive()
	node, dest := t.Node, t.Cwd
	paths, src, cut := fmPaths(f.Clip), f.ClipNode, f.Cut
	f.Clip, f.Cut = nil, false
	go func() {
		var err error
		if cut {
			err = a.api.Move(src, paths, dest, node)
		} else {
			err = a.api.Copy(src, paths, dest, node)
		}
		a.win.Update(func() {
			if err != nil {
				a.notify(api.ErrorMessage(err), "error")
				return
			}
			if cut {
				a.notify(fmt.Sprintf("Moved %s", fmCount(len(paths))), "success")
			} else {
				a.notify(fmt.Sprintf("Copied %s", fmCount(len(paths))), "success")
			}
			a.fmReload(true)
		})
	}()
}

// fmMoveInto moves files onto a folder, as dropping them there does.
func (a *app) fmMoveInto(srcNode string, paths []string, destNode, dest string) {
	if len(paths) == 0 {
		return
	}
	go func() {
		if err := a.api.Move(srcNode, paths, dest, destNode); err != nil {
			a.notify(api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify(fmt.Sprintf("Moved %s", fmCount(len(paths))), "success")
			a.fmReload(true)
		})
	}()
}

func fmCount(n int) string {
	return fmPlural(n, "item", "items")
}

// fmPlural words a count with its noun as a desktop file manager does:
// "1 item", "3 items".
func fmPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// clampI keeps v between lo and hi.
func clampI(v, lo, hi int) int { return max(lo, min(hi, v)) }

// ---------- renaming and creating ----------

// fmStartRename begins renaming a file in its row.
func (a *app) fmStartRename(f api.FileInfo) {
	fm := a.fmState()
	fm.Creating = false
	fm.RenamePath = f.Path
	fm.RenameOld = f.Name
	fm.RenameName = f.Name
}

// fmCommitRename renames the file whose name was edited.
func (a *app) fmCommitRename() {
	fm := a.fmState()
	pth, old := fm.RenamePath, fm.RenameOld
	name := strings.TrimSpace(fm.RenameName)
	fm.RenamePath, fm.RenameOld, fm.RenameName = "", "", ""
	if pth == "" || name == "" || name == old {
		return
	}
	t := a.fmActive()
	node, dir := t.Node, path.Dir(pth)
	go func() {
		if err := a.api.Rename(node, dir, old, name); err != nil {
			a.notify("Rename failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() { a.fmReload(true) })
	}()
}

func (a *app) fmCancelRename() {
	a.fmState().RenamePath, a.fmState().RenameOld, a.fmState().RenameName = "", "", ""
}

// fmNew starts a new file or folder, named in a row at the top of the list.
func (a *app) fmNew(kind string) {
	fm := a.fmState()
	a.fmCancelRename()
	fm.Creating = true
	fm.CreateKind = kind
	fm.CreateName = ""
	fm.createFocus = true
	a.fmExitSearch()
	t := a.fmActive()
	t.Sel = -1
	t.Chosen.Clear()
	t.List.ScrollTo(0, ui.Start)
}

// fmCommitCreate makes the new file or folder.
func (a *app) fmCommitCreate() {
	fm := a.fmState()
	kind, name := fm.CreateKind, strings.TrimSpace(fm.CreateName)
	fm.Creating, fm.CreateName = false, ""
	if name == "" {
		return
	}
	t := a.fmActive()
	node, dir := t.Node, t.Cwd
	go func() {
		var err error
		if kind == "folder" {
			err = a.api.Mkdir(node, dir, name)
		} else {
			err = a.api.Create(node, dir, name)
		}
		a.win.Update(func() {
			if err != nil {
				a.notify("Create failed: "+api.ErrorMessage(err), "error")
				return
			}
			a.fmReload(true)
			// Choose the new item, as Finder does.
			a.fmSelectByPath(node, dir, name)
		})
	}()
}

// fmSelectByPath chooses the item named name once the listing has it.
func (a *app) fmSelectByPath(node, dir, name string) {
	full := path.Join(dir, name)
	if dir == "/" {
		full = "/" + name
	}
	t := a.fmActive()
	if t.Node != node || t.Cwd != dir {
		return
	}
	for _, f := range t.Files {
		if f.Path == full {
			t.Chosen.Clear()
			t.Chosen.Add(f.Path)
			for i, g := range a.fmVisible(t) {
				if g.Path == full {
					t.Sel = i
					t.List.ScrollTo(i, ui.Center)
					t.Grid.ScrollIntoView(i)
				}
			}
			return
		}
	}
}

func (a *app) fmCancelInline() {
	a.fmState().Creating = false
	a.fmState().CreateName = ""
	a.fmCancelRename()
	a.fmState().EditPath = false
}

// ---------- deleting ----------

// fmAskDelete confirms deleting the chosen files, or one file.
func (a *app) fmAskDelete(list []api.FileInfo) {
	if len(list) == 0 {
		return
	}
	title := "Move to Trash"
	msg := fmt.Sprintf("%q goes to the server's trash, and can be restored from there.", list[0].Name)
	if len(list) > 1 {
		msg = fmPlural(len(list), "item", "items") + " go to the server's trash, and can be restored from there."
	}
	a.confirm = confirmState{
		Open:    true,
		Title:   title,
		Message: msg,
		Action:  func() { a.fmDelete(list) },
	}
}

func (a *app) fmDelete(list []api.FileInfo) {
	if len(list) == 0 {
		return
	}
	t := a.fmActive()
	node := t.Node
	paths := fmPaths(list)
	go func() {
		if err := a.api.Delete(node, paths); err != nil {
			a.notify("Delete failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify(fmt.Sprintf("Moved %s to Trash", fmCount(len(paths))), "success")
			t.Chosen.Clear()
			a.fmReload(true)
			a.fmLoadTrashCount()
		})
	}()
}

// ---------- archives ----------

// fmExtract unpacks an archive into the folder in view, asking for its
// password when it has one.
func (a *app) fmExtract(f api.FileInfo, password string) {
	t := a.fmActive()
	node, dir := t.Node, t.Cwd
	pth := f.Path
	go func() {
		if password == "" {
			if needs, err := a.api.CheckPassword(node, pth); err == nil && needs {
				a.win.Update(func() {
					a.fmState().PwdOpen = true
					a.fmState().PwdPath = pth
					a.fmState().PwdLabel = f.Name
					a.fmState().PwdValue = ""
					a.fmState().PwdWrong = false
				})
				return
			}
		}
		err := a.api.Extract(node, pth, dir, password)
		a.win.Update(func() {
			if err == nil {
				a.fmState().PwdOpen = false
				a.notify("Extracting "+f.Name, "info")
				return
			}
			var re *rpc.Error
			if ok := asRPCErr(err, &re); ok && (re.Code == rpc.CodePasswordReq || re.Code == rpc.CodePasswordWrong) {
				a.fmState().PwdOpen = true
				a.fmState().PwdPath = pth
				a.fmState().PwdLabel = f.Name
				a.fmState().PwdValue = ""
				a.fmState().PwdWrong = re.Code == rpc.CodePasswordWrong
				return
			}
			a.notify("Extract failed: "+api.ErrorMessage(err), "error")
		})
	}()
}

func asRPCErr(err error, target **rpc.Error) bool {
	if e, ok := err.(*rpc.Error); ok {
		*target = e
		return true
	}
	return false
}

// fmCompress packs the chosen files into an archive beside them.
func (a *app) fmCompress(list []api.FileInfo) {
	if len(list) == 0 {
		return
	}
	t := a.fmActive()
	name := "Archive.zip"
	if len(list) == 1 {
		base := strings.TrimSuffix(list[0].Name, path.Ext(list[0].Name))
		name = base + ".zip"
	}
	taken := map[string]bool{}
	for _, f := range t.Files {
		taken[f.Name] = true
	}
	stem := strings.TrimSuffix(name, ".zip")
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s (%d).zip", stem, i)
	}
	out := path.Join(t.Cwd, name)
	if t.Cwd == "/" {
		out = "/" + name
	}
	node := t.Node
	paths := fmPaths(list)
	go func() {
		if err := a.api.Compress(node, paths, out); err != nil {
			a.notify("Compress failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() { a.notify("Compressing into "+name, "info") })
	}()
}

// ---------- downloading and uploading ----------

// fmDownload saves a file with a native save dialog.
func (a *app) fmDownload(f api.FileInfo) {
	a.fmDownloadAt(a.fmActive().Node, f)
}

// fmDownloadAt saves a file on a node with a native save dialog.
func (a *app) fmDownloadAt(node string, f api.FileInfo) {
	go func() {
		target, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: a.win.Window(), DefaultPath: f.Name, Title: "Save " + f.Name,
		})
		if err != nil || target == "" {
			return
		}
		if err := a.downloadFileAt(node, f, target); err != nil {
			a.notify("Download failed: "+err.Error(), "error")
			return
		}
		a.notify("Saved "+f.Name, "success")
	}()
}

// fmPickUpload chooses files on this machine and sends them to the tab's
// folder.
func (a *app) fmPickUpload() {
	t := a.fmActive()
	node, dir := t.Node, t.Cwd
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win.Window(), Title: "Upload to " + dir, Multiple: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		for _, local := range paths {
			a.fmUploadOne(node, dir, local)
		}
	}()
}

// fmPickUploadFolder chooses a folder on this machine and sends the files
// in it to the tab's folder, keeping their place under it.
func (a *app) fmPickUploadFolder() {
	t := a.fmActive()
	node, dir := t.Node, t.Cwd
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win.Window(), Title: "Upload a folder to " + dir, Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		root := paths[0]
		a.fmUploadOne(node, dir, root)
	}()
}

// fmUploadPaths uploads files dropped on the window or the list.
func (a *app) fmUploadPaths(paths []string) {
	t := a.fmActive()
	node, dir := t.Node, t.Cwd
	for _, local := range paths {
		a.fmUploadOne(node, dir, local)
	}
}

// fmUploadOne sends one local file, or one folder with everything under
// it, with its progress in the status bar.
func (a *app) fmUploadOne(node, dir, local string) {
	info, err := os.Stat(local)
	if err != nil {
		a.notify("Cannot read "+filepath.Base(local), "error")
		return
	}
	if info.IsDir() {
		a.fmUploadTree(node, dir, local)
		return
	}
	up := &fmUpload{Name: filepath.Base(local), Dir: dir, Total: info.Size()}
	a.win.Update(func() { a.fmState().Uploads = append(a.fmState().Uploads, up) })
	go func() {
		err := a.uploadFileWithProgress(node, dir, local, filepath.Base(local), up)
		a.win.Update(func() {
			if err != nil {
				up.Err = api.ErrorMessage(err)
				a.notify("Upload failed: "+up.Err, "error")
			} else {
				a.notify("Uploaded "+up.Name, "success")
				a.fmReload(true)
			}
			a.fmForgetUpload(up)
		})
	}()
}

// fmUploadTree sends a local folder, and everything in it, as the web UI's
// folder upload does: the folder arrives on the server, with its shape.
func (a *app) fmUploadTree(node, dir, local string) {
	base := filepath.Base(local)
	var files []string
	var total int64
	_ = filepath.WalkDir(local, func(pth string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
			files = append(files, pth)
		}
		return nil
	})
	if len(files) == 0 {
		a.notify(base+" is empty", "info")
		return
	}
	up := &fmUpload{Name: base, Dir: dir, Total: total}
	a.win.Update(func() { a.fmState().Uploads = append(a.fmState().Uploads, up) })
	root := local
	go func() {
		if err := a.api.Mkdir(node, dir, base); err != nil {
			a.win.Update(func() {
				up.Err = api.ErrorMessage(err)
				a.notify("Upload failed: "+up.Err, "error")
				a.fmForgetUpload(up)
			})
			return
		}
		remote := path.Join(dir, base)
		if dir == "/" {
			remote = "/" + base
		}
		made := map[string]bool{remote: true}
		var failed error
		for _, f := range files {
			rel, err := filepath.Rel(root, f)
			if err != nil {
				continue
			}
			relDir := path.Dir(filepath.ToSlash(rel))
			target := remote
			if relDir != "." {
				target = path.Join(remote, relDir)
				// make each folder on the way, once
				acc := remote
				for _, part := range strings.Split(relDir, "/") {
					acc = path.Join(acc, part)
					if made[acc] {
						continue
					}
					if err := a.api.Mkdir(node, path.Dir(acc), path.Base(acc)); err != nil && !strings.Contains(strings.ToLower(err.Error()), "exist") {
						failed = err
						break
					}
					made[acc] = true
				}
				if failed != nil {
					break
				}
			}
			if err := a.uploadFileWithProgress(node, target, f, path.Base(f), up); err != nil {
				failed = err
				break
			}
		}
		a.win.Update(func() {
			if failed != nil {
				up.Err = api.ErrorMessage(failed)
				a.notify("Upload failed: "+up.Err, "error")
			} else {
				a.notify(fmt.Sprintf("Uploaded %s, %s", base, fmCount(len(files))), "success")
				a.fmReload(true)
			}
			a.fmForgetUpload(up)
		})
	}()
}

// fmForgetUpload drops a finished upload from the status bar after a
// moment, keeping a failed one long enough to be read.
func (a *app) fmForgetUpload(up *fmUpload) {
	wait := 4 * time.Second
	if up.Err != "" {
		wait = 10 * time.Second
	}
	time.AfterFunc(wait, func() {
		a.win.Update(func() {
			f := a.fmState()
			out := f.Uploads[:0]
			for _, u := range f.Uploads {
				if u != up {
					out = append(out, u)
				}
			}
			f.Uploads = out
		})
	})
}

// uploadFileWithProgress streams one file with the multipart endpoint the
// web UI uses, counting what went.
func (a *app) uploadFileWithProgress(node, dir, local, name string, up *fmUpload) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	base := strings.TrimRight(a.serverURL, "/")
	u := base + "/api/fs/" + node + "/upload"
	pr, err := newUploadRequest(u, dir, name, &progressReader{r: f, up: up, a: a})
	if err != nil {
		return err
	}
	pr.Header.Set("Authorization", "Bearer "+a.token)
	hc := &http.Client{Timeout: 6 * time.Hour}
	resp, err := hc.Do(pr)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return &httpError{status: resp.StatusCode, body: string(body)}
	}
	return nil
}

// progressReader counts a file as it is sent, telling the frame now and
// then so that the bar moves without a redraw per chunk.
type progressReader struct {
	r  io.Reader
	up *fmUpload
	a  *app
	mu sync.Mutex
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.mu.Lock()
		before := p.up.Done
		p.up.Done += int64(n)
		done := p.up.Done
		p.mu.Unlock()
		// A frame per 256 KiB, rather than per read.
		if done/(256<<10) != before/(256<<10) {
			p.a.win.Update(func() {})
		}
	}
	return n, err
}

// newUploadRequest builds the multipart POST the upload endpoint takes.
func newUploadRequest(url, dir, fileName string, body io.Reader) (*http.Request, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		_ = mw.WriteField("path", dir)
		fw, err := mw.CreateFormFile("file", fileName)
		if err == nil {
			_, err = io.Copy(fw, body)
		}
		if cerr := mw.Close(); err == nil {
			err = cerr
		}
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequest("POST", url, pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, nil
}

// ---------- sharing ----------

// shareExpiries are the terms a share link can have, as the web UI offers.
var shareExpiries = []struct {
	Label   string
	Seconds int64
}{
	{"Never expires", 0},
	{"1 day", 86400},
	{"7 days", 604800},
	{"30 days", 2592000},
}

// fmOpenShare opens the dialog that makes a public link to a file.
func (a *app) fmOpenShare(node string, f api.FileInfo) {
	if f.IsDir {
		a.notify("Only files can be shared", "info")
		return
	}
	a.shareOpen = true
	a.shareNode = node
	a.sharePath = f.Path
	a.shareName = f.Name
	a.shareURL = ""
	a.shareErr = ""
	a.shareBusy = false
	a.shareExpiry = 0
}

// fmCreateShare makes the link the dialog asks for.
func (a *app) fmCreateShare() {
	if a.shareBusy || a.api == nil {
		return
	}
	a.shareBusy = true
	a.shareErr = ""
	node, pth := a.shareNode, a.sharePath
	secs := shareExpiries[clampI(a.shareExpiry, 0, len(shareExpiries)-1)].Seconds
	go func() {
		token, url, err := a.api.ShareCreate(node, pth, secs)
		a.win.Update(func() {
			a.shareBusy = false
			if err != nil {
				a.shareErr = api.ErrorMessage(err)
				return
			}
			if url == "" {
				url = strings.TrimRight(a.serverURL, "/") + "/api/share/" + token
			}
			a.shareURL = url
		})
	}()
}

// fmCopyLink puts a file's public link on the clipboard, making one when
// it has none yet.
func (a *app) fmCopyLink(node string, f api.FileInfo) {
	if f.IsDir {
		a.notify("Only files can be shared", "info")
		return
	}
	if a.api == nil {
		return
	}
	pth := f.Path
	go func() {
		token, url, err := a.api.ShareCreate(node, pth, 0)
		if err != nil {
			a.notify("Cannot make the link: "+api.ErrorMessage(err), "error")
			return
		}
		if url == "" {
			url = strings.TrimRight(a.serverURL, "/") + "/api/share/" + token
		}
		a.win.Update(func() {
			mygo.Clipboard.WriteText(url)
			a.notify("Link copied", "success")
		})
	}()
}

// ---------- offline downloads ----------

// fmOpenOffline opens the dialog that has the server fetch URLs into the
// folder in view.
func (a *app) fmOpenOffline(t *fmTab) {
	a.offlineOpen = true
	a.offlineNode = t.Node
	a.offlineDir = t.Cwd
	a.offlineURLs = ""
	a.offlineErr = ""
	a.offlineBusy = false
}

// fmStartOffline sends the dialog's URLs to the server.
func (a *app) fmStartOffline() {
	if a.offlineBusy || a.api == nil {
		return
	}
	var urls []string
	for _, line := range strings.Split(a.offlineURLs, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "http://") && !strings.HasPrefix(line, "https://") {
			a.offlineErr = "Every URL must start with http:// or https://"
			return
		}
		urls = append(urls, line)
	}
	if len(urls) == 0 {
		a.offlineErr = "Enter at least one URL"
		return
	}
	a.offlineBusy = true
	a.offlineErr = ""
	node, dir := a.offlineNode, a.offlineDir
	go func() {
		err := a.api.OfflineDownload(node, dir, urls)
		a.win.Update(func() {
			a.offlineBusy = false
			if err != nil {
				a.offlineErr = api.ErrorMessage(err)
				return
			}
			a.offlineOpen = false
			a.notify(fmt.Sprintf("Downloading %s in the background", fmCount(len(urls))), "info")
		})
	}()
}

// ---------- downloading many ----------

// fmDownloadMany saves several files to a folder chosen once.
func (a *app) fmDownloadMany(node string, list []api.FileInfo) {
	go func() {
		dir, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win.Window(), Title: "Save to Folder", Directory: true,
		})
		if err != nil || len(dir) == 0 {
			return
		}
		dest := dir[0]
		saved := 0
		for _, f := range list {
			target := filepath.Join(dest, f.Name)
			// Never overwrite: a second copy gets a number, as Finder's does.
			stem := strings.TrimSuffix(f.Name, filepath.Ext(f.Name))
			ext := filepath.Ext(f.Name)
			for i := 2; fileExists(target); i++ {
				target = filepath.Join(dest, fmt.Sprintf("%s (%d)%s", stem, i, ext))
			}
			if err := a.downloadFileAt(node, f, target); err != nil {
				a.notify("Download failed: "+f.Name, "error")
				continue
			}
			saved++
		}
		a.notify(fmt.Sprintf("Saved %s", fmCount(saved)), "success")
	}()
}

// ---------- trash ----------

// fmOpenTrash shows the server's trash in the window.
func (a *app) fmOpenTrash() {
	f := a.fmState()
	f.Trash = true
	a.fmCancelInline()
	a.fmExitSearch()
	a.fmLoadTrash()
}

func (a *app) fmCloseTrash() {
	a.fmState().Trash = false
	a.fmReload(true)
}

func (a *app) fmLoadTrash() {
	f := a.fmState()
	t := a.fmActive()
	node := t.Node
	f.TrashLoading = true
	go func() {
		items, err := a.api.TrashList(node)
		a.win.Update(func() {
			f.TrashLoading = false
			if err != nil {
				a.notify(api.ErrorMessage(err), "error")
				return
			}
			f.TrashItems = items
			f.TrashChosen.Clear()
		})
	}()
}

// fmLoadTrashCount measures the trash for the sidebar's badge, without
// showing it.
func (a *app) fmLoadTrashCount() {
	if a.api == nil {
		return
	}
	t := a.fmActive()
	node := t.Node
	go func() {
		items, err := a.api.TrashList(node)
		if err != nil {
			return
		}
		a.win.Update(func() { a.fmState().TrashItems = items })
	}()
}

// fmTrashTargets returns the trash items an action works on.
func (a *app) fmTrashTargets() []api.TrashItem {
	f := a.fmState()
	var out []api.TrashItem
	for _, it := range f.TrashItems {
		if f.TrashChosen.Has(it.ID) {
			out = append(out, it)
		}
	}
	if len(out) == 0 && f.TrashSel >= 0 && f.TrashSel < len(f.TrashItems) {
		out = append(out, f.TrashItems[f.TrashSel])
	}
	return out
}

func (a *app) fmTrashRestore() {
	items := a.fmTrashTargets()
	if len(items) == 0 {
		return
	}
	t := a.fmActive()
	node := t.Node
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	go func() {
		if _, err := a.api.TrashRestore(node, ids); err != nil {
			a.notify("Restore failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify("Restored "+fmCount(len(ids)), "success")
			a.fmLoadTrash()
		})
	}()
}

func (a *app) fmTrashDelete() {
	items := a.fmTrashTargets()
	if len(items) == 0 {
		return
	}
	t := a.fmActive()
	node := t.Node
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	go func() {
		if err := a.api.TrashDelete(node, ids); err != nil {
			a.notify("Delete failed: "+api.ErrorMessage(err), "error")
			return
		}
		a.win.Update(func() {
			a.notify("Deleted "+fmCount(len(ids))+" for good", "success")
			a.fmLoadTrash()
		})
	}()
}

func (a *app) fmTrashEmpty() {
	if len(a.fmState().TrashItems) == 0 {
		return
	}
	t := a.fmActive()
	node := t.Node
	a.confirm = confirmState{
		Open:    true,
		Title:   "Empty Trash",
		Message: "Every item in the trash is deleted for good. This cannot be undone.",
		Action: func() {
			go func() {
				if err := a.api.TrashEmpty(node); err != nil {
					a.notify("Empty Trash failed: "+api.ErrorMessage(err), "error")
					return
				}
				a.win.Update(func() {
					a.notify("Trash emptied", "success")
					a.fmLoadTrash()
				})
			}()
		},
	}
}

// ---------- tabs ----------

func (a *app) fmNewTab() {
	f := a.fmState()
	t := a.fmActive()
	nt := newFMTab(t.Node, t.Cwd)
	f.Tabs = append(f.Tabs, nt)
	f.At = len(f.Tabs) - 1
	a.fmReload(false)
	a.fmWatch()
}

func (a *app) fmCloseTab(i int) {
	f := a.fmState()
	if i < 0 || i >= len(f.Tabs) {
		return
	}
	f.Tabs = append(f.Tabs[:i], f.Tabs[i+1:]...)
	if len(f.Tabs) == 0 {
		f.Tabs = append(f.Tabs, newFMTab(a.nodeID, "/"))
	}
	if f.At >= len(f.Tabs) {
		f.At = len(f.Tabs) - 1
	}
	if f.At < 0 {
		f.At = 0
	}
	t := a.fmActive()
	a.nodeID, a.cwd = t.Node, t.Cwd
	a.fmReload(false)
	a.fmWatch()
}

func (a *app) fmSelectTab(i int) {
	f := a.fmState()
	if i < 0 || i >= len(f.Tabs) || i == f.At {
		return
	}
	f.At = i
	t := f.Tabs[i]
	a.nodeID, a.cwd = t.Node, t.Cwd
	a.fmExitSearch()
	a.fmCancelInline()
	if len(t.Files) == 0 {
		a.fmReload(false)
	}
	a.fmWatch()
}

// fmSwitchNode moves the tab to another storage node's root.
func (a *app) fmSwitchNode(node string) {
	a.fmSwitchNodeAt(node, "/")
}

// fmSwitchNodeAt moves the tab to a folder on another node.
func (a *app) fmSwitchNodeAt(node, p string) {
	if p == "" {
		p = "/"
	}
	a.fmGo(node, p)
}

// fmToggleDetails shows or hides the details panel, and remembers it.
func (a *app) fmToggleDetails() {
	a.fmState().Details = !a.fmState().Details
	d := a.fmState().Details
	a.store.Update(func(pd *persisted) { pd.FMDetails = &d })
}

// fmToggleGrid switches between the list and the icons.
func (a *app) fmToggleGrid() {
	a.fmState().Grid = !a.fmState().Grid
	a.store.Update(func(pd *persisted) { pd.FMGrid = a.fmState().Grid })
}

// fmSetSort sorts by a column, reversing it when it was already the one.
func (a *app) fmSetSort(col string) {
	f := a.fmState()
	if f.Sort.Column == col {
		f.Sort.Descending = !f.Sort.Descending
	} else {
		f.Sort = ui.SortOrder{Column: col}
	}
	a.store.Update(func(pd *persisted) {
		pd.FMSort = f.Sort.Column
		pd.FMSortDesc = f.Sort.Descending
	})
}

// fmFolderSize asks the server to measure a folder, whose answer arrives
// as fs.stat_size.
func (a *app) fmFolderSize(f api.FileInfo) {
	t := a.fmActive()
	if !f.IsDir || !a.localNode(t.Node) {
		return
	}
	if _, ok := a.fmState().Sizes[f.Path]; ok {
		return
	}
	a.fmState().Sizes[f.Path] = api.DirSize{Size: -1}
	node := t.Node
	go func() {
		_, _ = a.api.Stat(node, f.Path)
	}()
}
