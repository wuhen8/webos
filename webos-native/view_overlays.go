package main

import (
	"path"
	"time"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/icons"
)

// ---------- editor ----------

func (a *app) viewEditor(c *ui.Context, p palette) {
	t := p.T
	open := a.editorOpen
	ui.Modal(c, &open, func() {
		ui.Column(c).WidthPercent(82).MaxWidth(1100).HeightPercent(82).Padding(16).Gap(10).
			Radius(12).Background(p.Card).Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Get("file-code")).FontSize(15).TextColor(t.TextMuted)
				ui.Column(c).Gap(0).Grow(1).Children(func() {
					ui.Text(c, a.editorTitle).FontSize(14).Bold().SingleLine()
					ui.Text(c, a.editorPath).FontSize(10).TextColor(t.TextMuted).SingleLine()
				})
				if a.editorDirty {
					ui.Badge(c, "Modified")
				}
				if ui.PrimaryButton(c, "Save").Disabled(!a.editorDirty).OnClick(func() { a.saveEditor() }).Clicked() {
				}
				if ui.Button(c, "Close").OnClick(func() { a.closeEditor() }).Clicked() {
				}
			})
			if a.editorErr != "" {
				ui.Text(c, a.editorErr).FontSize(11).TextColor(t.Danger)
			}
			area := ui.TextArea(c, &a.editorText).Grow(1).Font("monospace").FontSize(12).TabSize(4)
			area.OnChange(func() { a.editorDirty = true })
			ui.Text(c, "Saved straight to the server over the WebSocket API.").FontSize(10).TextColor(t.TextMuted)
		})
	})
	if !open {
		a.closeEditor()
	}
}

func (a *app) closeEditor() {
	a.editorOpen = false
	a.editorPath = ""
	a.editorText = ""
	a.editorDirty = false
	a.editorErr = ""
}

func (a *app) saveEditor() {
	nodeID, pth, text := a.editorNode, a.editorPath, a.editorText
	go func() {
		if err := a.api.Write(nodeID, pth, text); err != nil {
			a.win.Update(func() { a.editorErr = "Save failed: " + err.Error() })
			return
		}
		a.win.Update(func() {
			a.editorDirty = false
			a.editorErr = ""
			a.notify("Saved "+path.Base(pth), "success")
			a.fmReload(true)
		})
	}()
}

// ---------- preview ----------

func (a *app) viewPreview(c *ui.Context, p palette) {
	t := p.T
	open := a.previewKind != ""
	ui.Modal(c, &open, func() {
		ui.Column(c).WidthPercent(80).MaxWidth(1000).HeightPercent(80).Padding(16).Gap(10).
			Radius(12).Background(p.Card).Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Get("image")).FontSize(15).TextColor(t.TextMuted)
				ui.Text(c, a.editorTitle).FontSize(14).Bold().Grow(1).SingleLine()
				if ui.Button(c, "Close").Clicked() {
					a.closePreview()
				}
			})
			if a.previewErr != "" {
				ui.Text(c, a.previewErr).FontSize(12).TextColor(t.Danger)
				return
			}
			switch a.previewKind {
			case "image":
				if a.previewImage != nil {
					ui.Box(c).Grow(1).Background(p.Code).Radius(8).Padding(10).Center().Children(func() {
						ui.Image(c, a.previewImage).Fit(ui.Contain).MaxWidthPercent(100).MaxHeightPercent(100)
					})
				}
			case "text":
				ui.Scroll(c).Grow(1).Padding(12).Radius(8).Background(p.Code).Border(1, p.CodeBorder).Children(func() {
					ui.Text(c, a.previewText).Font("monospace").FontSize(11).Selectable()
				})
			}
		})
	})
	if !open {
		a.closePreview()
	}
}

func (a *app) closePreview() {
	a.previewKind = ""
	a.previewImage = nil
	a.previewText = ""
	a.previewErr = ""
}

// ---------- share link ----------

// viewShare draws the dialog that makes a public link to a file.
func (a *app) viewShare(c *ui.Context, p palette) {
	if !a.shareOpen {
		return
	}
	t := p.T
	open := a.shareOpen
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(440).Padding(20).Gap(12).Radius(12).Background(p.Card).
			Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(32, 32).Radius(10).Background(p.AccentSoft).Center().Children(func() {
					ui.Icon(c, icons.Get("link-2")).FontSize(16).TextColor(t.Accent)
				})
				ui.Column(c).Gap(1).Grow(1).Children(func() {
					ui.Text(c, "Share Link").FontSize(15).Bold()
					ui.Text(c, a.shareName).FontSize(11).TextColor(t.TextMuted).SingleLine()
				})
			})

			ui.Text(c, "Anyone with the link can download this file.").
				FontSize(12).TextColor(t.TextMuted).Balance()

			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "Link expires").FontSize(11).TextColor(t.TextMuted)
				ui.Row(c).Gap(6).Children(func() {
					for i, e := range shareExpiries {
						i, e := i, e
						btn := ui.Button(c, e.Label)
						if a.shareExpiry == i {
							btn.Background(p.AccentSoft).TextColor(t.Accent)
						}
						if btn.Clicked() {
							a.shareExpiry = i
							a.shareURL = ""
						}
					}
				})
			})

			if a.shareErr != "" {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(8, 10).Radius(8).
					Background(p.BadBg).Children(func() {
					ui.Icon(c, icons.Get("circle-alert")).FontSize(13).TextColor(t.Danger)
					ui.Text(c, a.shareErr).FontSize(11).TextColor(t.Danger).Grow(1)
				})
			}

			if a.shareURL != "" {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "The link").FontSize(11).TextColor(t.TextMuted)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).Padding(7, 9).Radius(7).Background(p.Code).
							Border(1, p.CodeBorder).Children(func() {
							ui.Text(c, a.shareURL).FontSize(11).Font("monospace").SingleLine()
						})
						if ui.PrimaryButton(c, "Copy").Clicked() {
							c.WriteClipboard(a.shareURL)
							a.notify("Link copied", "success")
						}
					})
				})
			}

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "Done").Clicked() {
					a.shareOpen = false
				}
				if a.shareURL == "" {
					label := "Create Link"
					if a.shareBusy {
						label = "Creating…"
					}
					if ui.PrimaryButton(c, label).Disabled(a.shareBusy).Clicked() {
						a.fmCreateShare()
					}
				}
			})
		})
	})
	if !open {
		a.shareOpen = false
	}
}

// ---------- offline download ----------

// viewOffline draws the dialog that has the server fetch URLs itself.
func (a *app) viewOffline(c *ui.Context, p palette) {
	if !a.offlineOpen {
		return
	}
	t := p.T
	open := a.offlineOpen
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(480).Padding(20).Gap(12).Radius(12).Background(p.Card).
			Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(32, 32).Radius(10).Background(p.AccentSoft).Center().Children(func() {
					ui.Icon(c, icons.Get("download")).FontSize(16).TextColor(t.Accent)
				})
				ui.Column(c).Gap(1).Grow(1).Children(func() {
					ui.Text(c, "Download from URL").FontSize(15).Bold()
					ui.Text(c, "The server fetches the files into "+a.offlineDir).
						FontSize(11).TextColor(t.TextMuted).SingleLine()
				})
			})
			ui.Text(c, "One address a line. The downloads run in the background; their progress shows in Activity.").
				FontSize(12).TextColor(t.TextMuted).Balance()
			ui.TextArea(c, &a.offlineURLs).Height(120).Font("monospace").FontSize(12).
				Placeholder("https://example.com/file.zip")
			if a.offlineErr != "" {
				ui.Text(c, a.offlineErr).FontSize(11).TextColor(t.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "Cancel").Clicked() {
					a.offlineOpen = false
				}
				label := "Start"
				if a.offlineBusy {
					label = "Starting…"
				}
				if ui.PrimaryButton(c, label).Disabled(a.offlineBusy).Clicked() {
					a.fmStartOffline()
				}
			})
		})
	})
	if !open {
		a.offlineOpen = false
	}
}

// ---------- toasts & confirm ----------

func (a *app) notify(msg, kind string) {
	a.win.Update(func() {
		a.toast = toastState{Message: msg, Kind: kind, At: time.Now()}
	})
}

func (a *app) viewToasts(c *ui.Context, p palette) {
	if a.toast.Message == "" {
		return
	}
	if time.Since(a.toast.At) > 4*time.Second {
		a.toast.Message = ""
		return
	}
	t := p.T
	col := t.Text
	bg := p.Card
	border := p.CardBorder
	icon := "info"
	switch a.toast.Kind {
	case "error":
		col = t.Danger
		bg = p.BadBg
		icon = "circle-alert"
	case "success":
		col = t.Success
		bg = p.GoodBg
		icon = "circle-check"
	}
	ui.Row(c).Absolute().Bottom(18).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(10, 16).Radius(10).
			Background(bg).Border(1, border).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.16)).
			Children(func() {
				ui.Icon(c, icons.Get(icon)).FontSize(15).TextColor(col)
				ui.Text(c, a.toast.Message).FontSize(12).TextColor(col)
			})
	})
}

func (a *app) viewConfirm(c *ui.Context, p palette) {
	if !a.confirm.Open {
		return
	}
	t := p.T
	open := a.confirm.Open
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(400).Padding(20).Gap(12).Radius(12).Background(p.Card).
			Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(32, 32).Radius(10).Background(p.BadBg).Center().Children(func() {
					ui.Icon(c, icons.Get("triangle-alert")).FontSize(17).TextColor(t.Danger)
				})
				ui.Text(c, a.confirm.Title).FontSize(15).Bold().Grow(1)
			})
			ui.Text(c, a.confirm.Message).FontSize(12).TextColor(t.TextMuted).Balance()
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "Cancel").Clicked() {
					a.confirm.Open = false
				}
				if ui.PrimaryButton(c, "Confirm").Clicked() {
					fn := a.confirm.Action
					a.confirm.Open = false
					if fn != nil {
						fn()
					}
				}
			})
		})
	})
	if !open {
		a.confirm.Open = false
	}
}
