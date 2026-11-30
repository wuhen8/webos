package main

import "github.com/egoist/mygo/ui"

// The client's palette: a calm, slightly warm light theme and a deep slate
// dark theme, with an indigo accent, so the desktop client feels related to
// the web UI without copying its exact colors.
func lightTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Background = ui.Hex("#f7f7f8")
	t.Surface = ui.Hex("#ffffff")
	t.SurfaceHover = ui.Hex("#f0f0f2")
	t.SurfacePressed = ui.Hex("#e6e6ea")
	t.Border = ui.Hex("#e2e2e6")
	t.Text = ui.Hex("#1c1c21")
	t.TextMuted = ui.Hex("#71717a")
	t.Accent = ui.Hex("#4f46e5")
	t.AccentHover = ui.Hex("#4338ca")
	t.AccentPressed = ui.Hex("#3730a3")
	t.AccentText = ui.Hex("#ffffff")
	t.Danger = ui.Hex("#dc2626")
	t.Warning = ui.Hex("#d97706")
	t.Success = ui.Hex("#16a34a")
	t.Selection = ui.RGBA(79, 70, 229, 0.22)
	t.Focus = ui.RGBA(79, 70, 229, 0.5)
	t.Scrollbar = ui.RGBA(0, 0, 0, 0.22)
	t.Radius = 7
	t.Spacing = 4
	return t
}

func darkTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = ui.Hex("#121215")
	t.Surface = ui.Hex("#1b1b1f")
	t.SurfaceHover = ui.Hex("#25252b")
	t.SurfacePressed = ui.Hex("#2f2f36")
	t.Border = ui.Hex("#2e2e35")
	t.Text = ui.Hex("#f2f2f4")
	t.TextMuted = ui.Hex("#9a9aa5")
	t.Accent = ui.Hex("#818cf8")
	t.AccentHover = ui.Hex("#a5b4fc")
	t.AccentPressed = ui.Hex("#6366f1")
	t.AccentText = ui.Hex("#111114")
	t.Danger = ui.Hex("#f87171")
	t.Warning = ui.Hex("#fbbf24")
	t.Success = ui.Hex("#4ade80")
	t.Selection = ui.RGBA(129, 140, 248, 0.3)
	t.Focus = ui.RGBA(129, 140, 248, 0.55)
	t.Scrollbar = ui.RGBA(255, 255, 255, 0.22)
	t.Radius = 7
	t.Spacing = 4
	return t
}

// activeTheme returns the theme for the current appearance.
func (a *app) activeTheme() *ui.Theme {
	if a.dark {
		return darkTheme()
	}
	return lightTheme()
}

// palette holds derived colors the views use.
type palette struct {
	T *ui.Theme

	Sidebar      ui.Color
	SidebarLine  ui.Color
	Card         ui.Color
	CardBorder   ui.Color
	Hover        ui.Color
	Code         ui.Color
	CodeBorder   ui.Color
	Overlay      ui.Color
	UserBubble   ui.Color
	UserText     ui.Color
	BotBubble    ui.Color
	BotBorder    ui.Color
	GoodBg       ui.Color
	WarnBg       ui.Color
	BadBg        ui.Color
	Rail         ui.Color
	ChartGrid    ui.Color
	AccentSoft   ui.Color
}

func (a *app) palette() palette {
	t := a.activeTheme()
	p := palette{T: t}
	if a.dark {
		p.Sidebar = ui.Hex("#161619")
		p.SidebarLine = ui.Hex("#2a2a31")
		p.Card = ui.Hex("#1a1a1f")
		p.CardBorder = ui.Hex("#2b2b33")
		p.Hover = ui.Hex("#26262d")
		p.Code = ui.Hex("#0e0e11")
		p.CodeBorder = ui.Hex("#2b2b33")
		p.Overlay = ui.RGBA(0, 0, 0, 0.55)
		p.UserBubble = ui.Hex("#4f46e5")
		p.UserText = ui.Hex("#ffffff")
		p.BotBubble = ui.Hex("#1d1d23")
		p.BotBorder = ui.Hex("#2f2f38")
		p.GoodBg = ui.RGBA(74, 222, 128, 0.12)
		p.WarnBg = ui.RGBA(251, 191, 36, 0.12)
		p.BadBg = ui.RGBA(248, 113, 113, 0.12)
		p.Rail = ui.Hex("#2a2a31")
		p.ChartGrid = ui.RGBA(255, 255, 255, 0.08)
		p.AccentSoft = ui.RGBA(129, 140, 248, 0.16)
	} else {
		p.Sidebar = ui.Hex("#f1f1f4")
		p.SidebarLine = ui.Hex("#e4e4e9")
		p.Card = ui.Hex("#ffffff")
		p.CardBorder = ui.Hex("#e6e6eb")
		p.Hover = ui.Hex("#ededf1")
		p.Code = ui.Hex("#f7f7f9")
		p.CodeBorder = ui.Hex("#e6e6eb")
		p.Overlay = ui.RGBA(0, 0, 0, 0.28)
		p.UserBubble = ui.Hex("#4f46e5")
		p.UserText = ui.Hex("#ffffff")
		p.BotBubble = ui.Hex("#ffffff")
		p.BotBorder = ui.Hex("#e6e6eb")
		p.GoodBg = ui.RGBA(22, 163, 74, 0.09)
		p.WarnBg = ui.RGBA(217, 119, 6, 0.09)
		p.BadBg = ui.RGBA(220, 38, 38, 0.08)
		p.Rail = ui.Hex("#e4e4e9")
		p.ChartGrid = ui.RGBA(0, 0, 0, 0.06)
		p.AccentSoft = ui.RGBA(79, 70, 229, 0.12)
	}
	return p
}
