package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// The desktop remembers itself: the windows it had, where they were, which
// were zoomed or minimized, and for each file manager the tabs it browsed.
// The next launch opens the same desktop, as an operating system's session
// does.

// appDefExists reports whether an app of a saved window still exists.
func appDefExists(id string) bool {
	for _, d := range appDefs {
		if d.ID == id {
			return true
		}
	}
	return false
}

// deskRestoreSession rebuilds the windows the desktop had when it was last
// left. It reports whether it restored any, so that a first launch can open
// the desktop's first window instead.
func (a *app) deskRestoreSession() bool {
	if a.qaMode {
		return false // the development driver starts from a clean desktop
	}
	pd := a.store.Get()
	// Another server has other folders: its desktop starts fresh.
	if pd.DeskServer != "" && pd.DeskServer != a.serverURL {
		return false
	}
	return a.deskRestoreFrom(pd.DeskWindows)
}

// deskRestoreFrom rebuilds a desktop from saved windows.
func (a *app) deskRestoreFrom(saves []deskWinSaved) bool {
	if len(saves) == 0 {
		return false
	}
	a.deskInit()
	cw, ch := a.desktopSize()

	var restored []*winInst
	var focused []bool // whether each restored window had the focus
	for _, s := range saves {
		if !appDefExists(s.App) {
			continue
		}
		def := appDefOf(s.App)
		w := &winInst{ID: a.desk.seq + 1, App: s.App}
		a.desk.seq++
		w.X, w.Y, w.W, w.H = s.X, s.Y, s.W, s.H
		w.W = max(w.W, def.MinW)
		w.H = max(w.H, def.MinH)
		// A window opened on a smaller screen still has its title bar
		// where the pointer can reach it.
		w.X = clampF(w.X, -w.W+120, max(0, cw-120))
		w.Y = clampF(w.Y, -20, max(0, ch-topBarH-dockH-40))
		w.Min = s.Min
		if s.Max {
			w.Prev = ui.Rect{X: s.Prev[0], Y: s.Prev[1], W: s.Prev[2], H: s.Prev[3]}
			w.Max = true
			a.deskFit(w, cw, ch)
		}
		if s.App == "files" {
			w.fm = &fmState{}
			a.fmInitFor(w.fm)
			for _, pl := range s.Tabs {
				if pl.Node == "" || pl.Path == "" {
					continue
				}
				w.fm.Tabs = append(w.fm.Tabs, newFMTab(pl.Node, pl.Path))
			}
			if len(w.fm.Tabs) == 0 {
				w.fm.Tabs = append(w.fm.Tabs, newFMTab(a.deskNode(), "~"))
			}
			w.fm.At = s.At
			if w.fm.At < 0 || w.fm.At >= len(w.fm.Tabs) {
				w.fm.At = 0
			}
		}
		restored = append(restored, w)
		focused = append(focused, s.Focus)
	}
	if len(restored) == 0 {
		return false
	}

	// The saved order is the stacking order: the last one was on top.
	var focusedWin *winInst
	for i, w := range restored {
		a.desk.z++
		w.Z = a.desk.z
		a.desk.wins = append(a.desk.wins, w)
		if focused[i] {
			focusedWin = w
		}
	}
	if focusedWin != nil {
		a.deskFocus(focusedWin)
	} else if top := a.deskActive(); top != nil {
		a.deskFocus(top)
	}

	// each file window opens the folder it was left in, and follows it
	for _, w := range restored {
		if w.fm == nil {
			continue
		}
		f := w.fm
		a.withFM(f, func() {
			a.fmReload(false)
			a.fmWatch()
		})
	}
	for _, w := range restored {
		a.onAppOpen(w.App)
	}
	a.fmLoadTrashCount()
	return true
}

// deskSessionSig is a short fingerprint of the desktop's layout: what
// changes when a window moves, resizes, opens, closes, zooms, minimizes or
// browses somewhere else.
func (a *app) deskSessionSig() string {
	if a.desk == nil {
		return ""
	}
	var b strings.Builder
	for _, w := range a.desk.wins {
		fmt.Fprintf(&b, "%s|%.0f,%.0f,%.0fx%.0f|%t%t|%t", w.App, w.X, w.Y, w.W, w.H, w.Max, w.Min, a.desk.focus == w.ID)
		if w.fm != nil {
			for _, t := range w.fm.Tabs {
				fmt.Fprintf(&b, "|%s:%s", t.Node, t.Cwd)
			}
			fmt.Fprintf(&b, "|@%d", w.fm.At)
		}
		b.WriteByte(';')
	}
	return b.String()
}

// deskSaveTick keeps the saved desktop in step with the one on the screen.
// It writes once the layout has held still for a moment, so that dragging
// a window does not write the file on every frame.
func (a *app) deskSaveTick() {
	if a.qaMode || a.desk == nil || a.phase != phaseReady {
		return
	}
	sig := a.deskSessionSig()
	if sig == a.deskSaved {
		return
	}
	if sig != a.deskSig {
		a.deskSig = sig
		a.deskStable = time.Now()
		return
	}
	if time.Since(a.deskStable) < 700*time.Millisecond {
		return
	}
	a.deskSaved = sig
	a.deskPersist()
}

// deskPersist writes the desktop's windows to the machine now.
func (a *app) deskPersist() {
	if a.desk == nil {
		return
	}
	saved := a.deskSnapshot()
	a.store.Update(func(pd *persisted) {
		pd.DeskWindows = saved
		pd.DeskServer = a.serverURL
	})
	a.deskSaved = a.deskSessionSig()
}

// deskSnapshot is the desktop's windows as they are kept, in stacking
// order, with the one that had the focus marked.
func (a *app) deskSnapshot() []deskWinSaved {
	if a.desk == nil {
		return nil
	}
	wins := make([]*winInst, len(a.desk.wins))
	copy(wins, a.desk.wins)
	sort.SliceStable(wins, func(i, j int) bool { return wins[i].Z < wins[j].Z })

	focused := a.deskActive()
	saved := make([]deskWinSaved, 0, len(wins))
	for _, w := range wins {
		s := deskWinSaved{
			App: w.App, X: w.X, Y: w.Y, W: w.W, H: w.H,
			Max: w.Max, Min: w.Min, Focus: focused != nil && focused.ID == w.ID,
			Prev: [4]float32{w.Prev.X, w.Prev.Y, w.Prev.W, w.Prev.H},
		}
		if w.fm != nil {
			for _, t := range w.fm.Tabs {
				s.Tabs = append(s.Tabs, fmPlace{Node: t.Node, Path: t.Cwd})
			}
			s.At = w.fm.At
		}
		saved = append(saved, s)
	}
	return saved
}
