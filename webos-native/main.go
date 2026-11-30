// Command webos-native is a desktop client for a WebOS server, written in Go
// with MyGo's native UI. It speaks the server's JSON-RPC WebSocket API and
// leaves the server's web UI untouched.
package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	store := OpenStore()
	a := &app{
		store:   store,
		section: "dashboard",
		nodeID:  "local_1",
		cwd:     "/",
		needSetup: false,
	}
	a.web = &webHandle{}
	a.term = &terminalHandle{}

	mygo.App.WhenReady(func() {
		if pd := store.Get(); pd.ServerURL != "" {
			a.serverURL = pd.ServerURL
		} else {
			a.serverURL = "http://localhost:8080"
		}
		if store.Get().Theme == "dark" {
			a.dark = true
		}

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:            "WebOS",
			Width:            1240,
			Height:           820,
			MinWidth:         900,
			MinHeight:        600,
			StateKey:         "main",
			TitleBarStyle:    mygo.TitleBarHiddenInset,
			TrafficLightPosition: &mygo.Point{X: 14, Y: 12},
			HideWindowButtons: true,
			Content:          ui.View(a.view),
		})
		a.win.Set(win)
		// The desktop draws its own menu bar; the system menu keeps only
		// the app's roles.
		win.SetMenu(a.appMenu())

		a.tryRestore()
		// The desktop's windows are written once more as the app quits,
		// so that a change made in the last second is not lost.
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.deskPersist() })
		a.win.Update(func() {})
		runQA(a, win)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	os.Exit(0)
}

// appMenu is the application menu the system shows: the edit roles, the
// window's, and the app's own.
func (a *app) appMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "File",
			Submenu: []*mygo.MenuItem{
				{Label: "New Window", Accelerator: "CmdOrCtrl+N", Click: func(*mygo.MenuItem, *mygo.Window) {
					a.win.Update(func() {
						if w := a.deskActive(); w != nil {
							a.deskOpen(w.App)
						} else {
							a.deskOpen("files")
						}
					})
				}},
				{Label: "Close Window", Accelerator: "CmdOrCtrl+W", Click: func(*mygo.MenuItem, *mygo.Window) {
					a.win.Update(func() { a.deskClose(a.deskActive()) })
				}},
				mygo.Separator(),
				{Label: "Sign out", Click: func(*mygo.MenuItem, *mygo.Window) {
					a.win.Update(func() { a.logout() })
				}},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			},
		},
		{
			Label: "Edit",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleUndo}, {Role: mygo.RoleRedo}, mygo.Separator(),
				{Role: mygo.RoleCut}, {Role: mygo.RoleCopy}, {Role: mygo.RolePaste},
				{Role: mygo.RoleSelectAll},
			},
		},
		{
			Label: "View",
			Submenu: []*mygo.MenuItem{
				{Label: "Files", Accelerator: "CmdOrCtrl+1", Click: a.goSection("files")},
				{Label: "Terminal", Accelerator: "CmdOrCtrl+2", Click: a.goSection("terminal")},
				{Label: "Containers", Accelerator: "CmdOrCtrl+3", Click: a.goSection("docker")},
				{Label: "Assistant", Accelerator: "CmdOrCtrl+4", Click: a.goSection("chat")},
				{Label: "Activity", Accelerator: "CmdOrCtrl+5", Click: a.goSection("tasks")},
				{Label: "System", Accelerator: "CmdOrCtrl+6", Click: a.goSection("system")},
				{Label: "Settings", Accelerator: "CmdOrCtrl+7", Click: a.goSection("settings")},
				mygo.Separator(),
				{Label: "Toggle theme", Accelerator: "CmdOrCtrl+Shift+T", Click: func(*mygo.MenuItem, *mygo.Window) {
					a.win.Update(func() { a.toggleTheme() })
				}},
			},
		},
		{Role: mygo.RoleWindowMenu},
	})
}

// goSection returns a menu action that opens a section's window.
func (a *app) goSection(id string) func(*mygo.MenuItem, *mygo.Window) {
	return func(*mygo.MenuItem, *mygo.Window) {
		a.win.Update(func() { a.deskOpen(id) })
	}
}
