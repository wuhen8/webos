package main

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"webos-native/internal/icons"
)

// viewLogin draws the connection and sign-in screen.
func (a *app) viewLogin(c *ui.Context) {
	p := a.palette()
	t := p.T

	ui.Column(c).Fill().Background(t.Background).Center().Children(func() {
		card := ui.Column(c).Width(400).Padding(32).Gap(16).Radius(16).
			Background(p.Card).Border(1, p.CardBorder).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.10))

		card.Children(func() {
			// mark
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(44, 44).Radius(12).
					Gradient(ui.Hex("#6366f1"), ui.Hex("#8b5cf6"), 135).
					Center().Children(func() {
						ui.Icon(c, icons.Get("monitor")).Size(24, 24).TextColor(ui.Hex("#ffffff"))
					})
				ui.Column(c).Gap(1).Children(func() {
					ui.Text(c, "WebOS").FontSize(20).Bold()
					ui.Text(c, "Desktop client").FontSize(12).TextColor(t.TextMuted)
				})
			})

			ui.Text(c, "Sign in to your WebOS server").FontSize(14).TextColor(t.TextMuted)

			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "Server").FontSize(12).TextColor(t.TextMuted)
				ui.TextInput(c, &a.serverURL).Placeholder("http://localhost:8080").
					Label("Server").Submitted()
			})

			if a.needSetup {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "Set the server's password").FontSize(12).TextColor(t.TextMuted)
					ui.TextInput(c, &a.setupPwd).Password().Placeholder("New password").
						Label("Password").Submitted()
					ui.TextInput(c, &a.setupConfirm).Password().Placeholder("Repeat password").
						Label("Repeat password").Submitted()
				})
				ui.Text(c, "This server has no password yet. Choose one to finish its setup.").
					FontSize(12).TextColor(t.Warning)
			} else {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "Password").FontSize(12).TextColor(t.TextMuted)
					ui.TextInput(c, &a.loginPwd).Password().Placeholder("Password").
						Label("Password").Submitted()
				})
			}

			if a.loginErr != "" {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(8, 10).Radius(8).
					Background(p.BadBg).Children(func() {
					ui.Icon(c, icons.Get("circle-alert")).FontSize(14).TextColor(t.Danger)
					ui.Text(c, a.loginErr).FontSize(12).TextColor(t.Danger).Grow(1)
				})
			}

			label := "Sign in"
			if a.needSetup {
				label = "Set password and sign in"
			}
			if a.busy {
				label = "Connecting…"
			}
			btn := ui.PrimaryButton(c, label).FillWidth().Disabled(a.busy)
			if btn.Clicked() || (c.Shortcut(0, ui.KeyEnter) && !a.busy) {
				a.doLogin()
			}

			ui.Text(c, "The client connects to the WebOS backend's HTTP and WebSocket API. The server keeps serving its web UI as before.").
				FontSize(11).TextColor(t.TextMuted).Balance()
		})
	})
}

// sectionDef is one entry of the main navigation.
type sectionDef struct {
	ID    string
	Label string
	Icon  string
	Hint  string
}

var sections = []sectionDef{
	{"dashboard", "Overview", "gauge", "System at a glance"},
	{"files", "Files", "folder", "Browse and edit files"},
	{"terminal", "Terminal", "terminal", "A shell on the server"},
	{"docker", "Containers", "container", "Docker containers and images"},
	{"chat", "Assistant", "sparkles", "Talk to the built-in AI"},
	{"tasks", "Tasks", "activity", "Background jobs and progress"},
	{"settings", "Settings", "settings", "Connection and appearance"},
}

// webSection is offered only where the platform can show a web view: it embeds
// the server's own web desktop, which stays available exactly as before.
var webSection = sectionDef{"web", "Web desktop", "globe", "The server's web UI, embedded"}

func (a *app) sections() []sectionDef {
	if a.web != nil && mygo.WebViewAvailable() {
		return append(append([]sectionDef{}, sections...), webSection)
	}
	return sections
}

// view draws the main window once signed in.
func (a *app) view(c *ui.Context) {
	c.SetTheme(a.activeTheme())
	switch a.phase {
	case phaseLogin:
		a.viewLogin(c)
	case phaseConnecting:
		a.viewConnecting(c)
	default:
		a.viewMain(c)
	}
}

func (a *app) viewConnecting(c *ui.Context) {
	p := a.palette()
	t := p.T
	ui.Column(c).Fill().Background(t.Background).Center().Gap(14).Children(func() {
		ui.Spinner(c).Size(28, 28).TextColor(t.Accent)
		ui.Text(c, "Connecting to "+a.serverURL).FontSize(14).TextColor(t.TextMuted)
		ui.Button(c, "Back").OnClick(func() { a.logout() })
	})
}

// viewMain draws the desktop once the client is signed in.
func (a *app) viewMain(c *ui.Context) {
	a.viewDesktop(c)
}

func (a *app) hostLabel() string {
	s := strings.TrimPrefix(strings.TrimPrefix(a.serverURL, "http://"), "https://")
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "not connected"
	}
	return s
}

func initials(name string) string {
	if name == "" {
		return "?"
	}
	r := []rune(strings.ToUpper(name))
	if len(r) == 0 {
		return "?"
	}
	if len(r) == 1 {
		return string(r[0])
	}
	return string(r[0])
}
