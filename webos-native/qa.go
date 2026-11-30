package main

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

// runQA drives the client for development checks: it signs in with the
// credentials in the environment, visits each section, saves a screenshot of
// each, and quits. It does nothing unless WEBOS_QA_DIR is set.
//
//	WEBOS_QA_DIR=/tmp/shots WEBOS_QA_SERVER=http://localhost:8080 \
//	WEBOS_QA_PASSWORD=secret ./webos-native
func runQA(a *app, win *mygo.Window) {
	dir := os.Getenv("WEBOS_QA_DIR")
	if dir == "" {
		return
	}
	server := os.Getenv("WEBOS_QA_SERVER")
	password := os.Getenv("WEBOS_QA_PASSWORD")
	_ = os.MkdirAll(dir, 0o755)
	a.qaMode = true

	go func() {
		time.Sleep(1200 * time.Millisecond)
		shot(win, filepath.Join(dir, "01-login.png"))

		if server != "" && password != "" {
			win.Update(func() {
				a.serverURL = server
				a.loginPwd = password
				a.needSetup = false
				a.doLogin()
			})
			time.Sleep(2500 * time.Millisecond)
			shot(win, filepath.Join(dir, "02-desktop.png"))

			for _, s := range []struct {
				app, file string
			}{
				{"files", "03-files.png"},
				{"terminal", "04-terminal.png"},
				{"docker", "05-docker.png"},
				{"chat", "06-chat.png"},
				{"tasks", "07-tasks.png"},
				{"system", "08-system.png"},
				{"settings", "09-settings.png"},
				{"web", "10-web.png"},
			} {
				win.Update(func() { a.deskOpen(s.app) })
				time.Sleep(1600 * time.Millisecond)
				shot(win, filepath.Join(dir, s.file))
				if s.app == "web" {
					// The window's own capture holds only the native content,
					// so the embedded page is saved on its own too.
					a.web.mu.Lock()
					wv := a.web.wv
					a.web.mu.Unlock()
					if wv != nil {
						if png, err := wv.CapturePage(); err == nil {
							_ = os.WriteFile(filepath.Join(dir, "10b-webview.png"), png, 0o644)
							log.Printf("qa: wrote 10b-webview.png (%d bytes)", len(png))
						}
					}
				}
			}

			// the desktop with several windows stacked, in the dark theme
			win.Update(func() {
				a.deskOpen("system")
				a.deskOpen("files")
				a.dark = true
			})
			time.Sleep(900 * time.Millisecond)
			shot(win, filepath.Join(dir, "11-desktop-dark.png"))
			win.Update(func() { a.dark = false })

			// the launcher's two faces
			win.Update(func() { a.openSpotlight() })
			time.Sleep(700 * time.Millisecond)
			shot(win, filepath.Join(dir, "12-spotlight.png"))
			win.Update(func() {
				a.launch.Query = "term"
				a.launchSearch()
			})
			time.Sleep(900 * time.Millisecond)
			shot(win, filepath.Join(dir, "13-spotlight-query.png"))
			win.Update(func() {
				a.closeLauncher()
				a.openLaunchpad()
			})
			time.Sleep(700 * time.Millisecond)
			shot(win, filepath.Join(dir, "14-launchpad.png"))
			win.Update(func() { a.closeLauncher() })

			// the desktop's memory: what it saves, it opens again
			win.Update(func() {
				a.deskOpen("system")
				saves := a.deskSnapshot()
				a.desk.wins = nil
				a.desk.focus = 0
				if !a.deskRestoreFrom(saves) {
					log.Printf("qa: the desktop restored nothing")
				}
			})
			time.Sleep(1500 * time.Millisecond)
			shot(win, filepath.Join(dir, "15-desktop-restored.png"))

			if os.Getenv("WEBOS_QA_FM") != "" {
				qaFiles(a, win, dir)
			}
		}
		mygo.App.Quit()
	}()
}

// qaFiles walks the file manager's places and modes, capturing each, for
// the frames a screenshot of one section does not reach.
func qaFiles(a *app, win *mygo.Window, dir string) {
	step := func(name string, fn func(), wait time.Duration) {
		win.Update(fn)
		time.Sleep(wait)
		shot(win, filepath.Join(dir, name))
	}

	step("20-fm-home.png", func() {
		a.dark = false
		if w := a.deskOpen("files"); w != nil {
			a.withFM(w.fm, func() { a.fmGo("local_1", "~") })
		}
	}, 1500*time.Millisecond)

	step("21-fm-docs.png", func() {
		a.fmGo("local_1", "~/Documents")
	}, 1200*time.Millisecond)

	step("22-fm-grid.png", func() {
		a.fmToggleGrid()
	}, 1200*time.Millisecond)

	step("23-fm-grid-pictures.png", func() {
		a.fmGo("local_1", "~/Pictures")
	}, 2000*time.Millisecond)

	step("24-fm-list-selected.png", func() {
		a.fmToggleGrid()
		a.fmGo("local_1", "~/Documents")
	}, 1500*time.Millisecond)

	step("25-fm-details.png", func() {
		a.fmState().Details = true
		t := a.fmActive()
		shown := a.fmVisible(t)
		if len(shown) > 0 {
			t.Chosen.Clear()
			t.Chosen.Add(shown[0].Path)
			t.Sel = 0
		}
	}, 800*time.Millisecond)

	step("26-fm-new.png", func() {
		a.fmNew("folder")
		a.fmState().CreateName = "New folder"
	}, 800*time.Millisecond)

	step("27-fm-rename.png", func() {
		a.fmCancelInline()
		t := a.fmActive()
		shown := a.fmVisible(t)
		if len(shown) > 0 {
			a.fmStartRename(shown[0])
		}
	}, 800*time.Millisecond)

	step("28-fm-trash.png", func() {
		a.fmCancelInline()
		a.fmOpenTrash()
	}, 1500*time.Millisecond)

	step("29-fm-multi.png", func() {
		a.fmCloseTrash()
		t := a.fmActive()
		t.Chosen.Clear()
		shown := a.fmVisible(t)
		for i := 0; i < len(shown) && i < 3; i++ {
			t.Chosen.Add(shown[i].Path)
		}
		t.Sel = 0
	}, 1200*time.Millisecond)

	step("30-fm-dark.png", func() {
		a.dark = true
	}, 900*time.Millisecond)

	step("31-fm-dark-grid.png", func() {
		a.fmGo("local_1", "~/Pictures")
		a.fmToggleGrid()
	}, 1500*time.Millisecond)

	step("32-fm-deep-search.png", func() {
		a.fmToggleGrid()
		a.fmGo("local_1", "~/Documents")
		a.fmState().Query = "read"
		a.fmDeepSearch()
	}, 1500*time.Millisecond)
}

func shot(win *mygo.Window, path string) {
	png, err := win.CapturePage()
	if err != nil {
		log.Printf("qa: capture %s: %v", path, err)
		return
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		log.Printf("qa: write %s: %v", path, err)
		return
	}
	log.Printf("qa: wrote %s (%d bytes)", path, len(png))
}
