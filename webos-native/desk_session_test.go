package main

import (
	"path/filepath"
	"testing"
	"time"
)

// newTestApp is an app with a store of its own and a desktop, for the
// tests that check what the desktop remembers.
func newTestApp(t *testing.T) *app {
	t.Helper()
	st := &Store{path: filepath.Join(t.TempDir(), "config.json")}
	a := &app{store: st, serverURL: "http://test", nodeID: "local_1", cwd: "/"}
	a.web = &webHandle{}
	a.term = &terminalHandle{}
	a.deskInit()
	return a
}

// TestDeskSessionRoundTrip saves a desktop and opens it again, as a launch
// after a quit does.
func TestDeskSessionRoundTrip(t *testing.T) {
	a := newTestApp(t)

	f := a.deskOpen("files")
	a.withFM(f.fm, func() {
		a.fmGo("local_1", "~/Documents")
		a.fmNewTab()
		a.fmGo("local_1", "~/Pictures")
	})
	f.X, f.Y, f.W, f.H = 100, 60, 900, 600

	term := a.deskOpen("terminal")
	term.X, term.Y = 300, 200
	a.deskMinimize(term)

	sys := a.deskOpen("system")
	a.deskToggleMax(sys)
	focusID := f.ID
	a.deskFocus(f)
	if a.desk.focus != focusID {
		t.Fatalf("focus = %d, want %d", a.desk.focus, focusID)
	}

	a.deskPersist()

	pd := a.store.Get()
	if len(pd.DeskWindows) != 3 {
		t.Fatalf("saved %d windows, want 3", len(pd.DeskWindows))
	}
	if pd.DeskServer != "http://test" {
		t.Fatalf("saved server = %q", pd.DeskServer)
	}

	// a new launch: the same store, an empty desktop
	b := &app{store: a.store, serverURL: "http://test", nodeID: "local_1", cwd: "/"}
	b.web = &webHandle{}
	b.term = &terminalHandle{}
	if !b.deskRestoreSession() {
		t.Fatal("nothing restored")
	}
	if len(b.desk.wins) != 3 {
		t.Fatalf("restored %d windows, want 3", len(b.desk.wins))
	}

	var files, terms, systems []*winInst
	for _, w := range b.desk.wins {
		switch w.App {
		case "files":
			files = append(files, w)
		case "terminal":
			terms = append(terms, w)
		case "system":
			systems = append(systems, w)
		}
	}
	if len(files) != 1 || len(terms) != 1 || len(systems) != 1 {
		t.Fatalf("restored %d files, %d terminals, %d systems", len(files), len(terms), len(systems))
	}

	fw := files[0]
	if fw.X != 100 || fw.Y != 60 || fw.W != 900 || fw.H != 600 {
		t.Errorf("file window at %.0f,%.0f %.0fx%.0f", fw.X, fw.Y, fw.W, fw.H)
	}
	if fw.fm == nil || len(fw.fm.Tabs) != 2 {
		t.Fatalf("restored file manager with %d tabs, want 2", len(fw.fm.Tabs))
	}
	if got := fw.fm.Tabs[0].Cwd; got != "~/Documents" {
		t.Errorf("tab 0 at %q, want ~/Documents", got)
	}
	if got := fw.fm.Tabs[1].Cwd; got != "~/Pictures" {
		t.Errorf("tab 1 at %q, want ~/Pictures", got)
	}
	if !terms[0].Min {
		t.Error("the minimized terminal came back shown")
	}
	if !systems[0].Max {
		t.Error("the zoomed system window came back unzoomed")
	}
	if b.deskActive() == nil || b.deskActive().App != "files" {
		t.Errorf("focus came back on %v, want files", b.deskActive())
	}

	// the desktop of another server starts fresh
	c := &app{store: a.store, serverURL: "http://other", nodeID: "local_1"}
	c.web = &webHandle{}
	c.term = &terminalHandle{}
	if c.deskRestoreSession() {
		t.Error("restored a desktop saved on another server")
	}
}

// TestDeskSaveTick checks that a layout is written once it holds still, and
// not while it is still moving.
func TestDeskSaveTick(t *testing.T) {
	a := newTestApp(t)
	a.phase = phaseReady
	a.deskOpen("files")

	a.deskSaveTick()
	if len(a.store.Get().DeskWindows) != 0 {
		t.Fatal("wrote the layout before it held still")
	}
	// the same layout, twice: the clock starts at the first look
	a.deskStable = a.deskStable.Add(-time.Second)
	a.deskSaveTick()
	if len(a.store.Get().DeskWindows) != 1 {
		t.Fatalf("saved %d windows, want 1", len(a.store.Get().DeskWindows))
	}

	// moving a window makes it wait again
	w := a.desk.wins[0]
	w.X += 40
	a.deskSaveTick()
	if got := a.store.Get().DeskWindows[0].X; got == w.X {
		t.Error("saved a window that was still being moved")
	}
}
