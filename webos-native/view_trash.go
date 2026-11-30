package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

// ---------- the trash ----------

// fmTrashBody shows the server's trash, from which what was deleted can be
// restored or removed for good.
func (a *app) fmTrashBody(c *ui.Context, p palette) {
	f := a.fmState()
	tt := p.T

	ui.Column(c).Grow(1).Children(func() {
		// its own header: what it is, and the two actions
		ui.Row(c).Gap(8).Padding(10, 14).AlignItems(ui.Center).Background(p.Card).
			BorderWidth(0, 0, 1, 0).BorderColor(p.SidebarLine).Children(func() {
			ui.Icon(c, icons.Get("trash-2")).FontSize(15).TextColor(tt.TextMuted)
			ui.Column(c).Gap(1).Children(func() {
				ui.Text(c, "Trash").FontSize(13).Bold()
				ui.Text(c, "Deleted items stay here until you empty it.").
					FontSize(11).TextColor(tt.TextMuted)
			})
			ui.Spacer(c)
			chosen := f.TrashChosen.Len()
			if ui.Button(c, "Restore").Disabled(chosen == 0).Clicked() {
				a.fmTrashRestore()
			}
			if ui.Button(c, "Delete").Disabled(chosen == 0).Clicked() {
				a.fmTrashDelete()
			}
			if ui.Button(c, "Empty Trash").Disabled(len(f.TrashItems) == 0).Clicked() {
				a.fmTrashEmpty()
			}
			if ui.Button(c, "Close").Clicked() {
				a.fmCloseTrash()
			}
		})

		if f.TrashLoading && len(f.TrashItems) == 0 {
			ui.Row(c).Gap(8).Padding(16).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Size(14, 14).TextColor(tt.TextMuted)
				ui.Text(c, "Loading the trash…").FontSize(12).TextColor(tt.TextMuted)
			})
			return
		}
		if len(f.TrashItems) == 0 {
			emptyState(c, p, "trash-2", "The trash is empty",
				"Files you move to the trash from any folder on this node wait here.")
			return
		}

		f.TrashList.Key = func(i int) any { return f.TrashItems[i].ID }
		f.TrashList.Label = func(i int) string { return f.TrashItems[i].Name }
		f.TrashList.Selected = &f.TrashSel
		f.TrashList.Selection = &f.TrashChosen
		f.TrashList.RoundRows = true
		f.TrashList.MenuKeepsSelection = true
		f.TrashList.CellMenu = func(m *ui.Menu, row, col int) {
			if row < 0 || row >= len(f.TrashItems) {
				return
			}
			it := f.TrashItems[row]
			if m.Item("Restore").ID("restore").Chosen() {
				f.TrashChosen.Clear()
				f.TrashChosen.Add(it.ID)
				a.fmTrashRestore()
			}
			if m.Item("Delete for Good").ID("delete").Danger().Chosen() {
				f.TrashChosen.Clear()
				f.TrashChosen.Add(it.ID)
				a.fmTrashDelete()
			}
		}
		cols := []ui.TableColumn{
			{Title: "Name", ID: "name", Sortable: true, MinWidth: 200},
			{Title: "From", ID: "from", MinWidth: 200},
			{Title: "Size", ID: "size", Width: 84, Align: ui.End},
			{Title: "Deleted", ID: "deleted", Width: 150},
		}
		ui.Table(c, &f.TrashList, cols, len(f.TrashItems), func(row, col int) {
			if row < 0 || row >= len(f.TrashItems) {
				return
			}
			it := f.TrashItems[row]
			switch col {
			case 0:
				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					icon := "file"
					if it.IsDir {
						icon = "folder"
					}
					col := tt.TextMuted
					if it.IsDir {
						col = tt.Accent
					}
					ui.Icon(c, icons.Get(icon)).FontSize(15).TextColor(col)
					ui.Text(c, it.Name).FontSize(12).SingleLine()
				})
			case 1:
				ui.Text(c, it.OriginalPath).FontSize(11).TextColor(tt.TextMuted).SingleLine()
			case 2:
				ui.Text(c, humanSize(it.Size)).FontSize(11).TextColor(tt.TextMuted)
			case 3:
				ui.Text(c, fmTime(time.Unix(it.DeletedAt, 0))).
					FontSize(11).TextColor(tt.TextMuted)
			}
		}).Grow(1).Submitted()
	})
}

// ---------- an encrypted archive's password ----------

// fmPasswordDialog asks for the password of an archive that has one.
func (a *app) fmPasswordDialog(c *ui.Context, p palette) {
	f := a.fmState()
	tt := p.T
	if !f.PwdOpen {
		return
	}
	open := true
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(400).Padding(20).Gap(12).Radius(12).Background(p.Card).
			Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(32, 32).Radius(10).Background(p.AccentSoft).Center().Children(func() {
					ui.Icon(c, icons.Get("lock")).FontSize(16).TextColor(tt.Accent)
				})
				ui.Column(c).Gap(1).Grow(1).Children(func() {
					ui.Text(c, "Password needed").FontSize(15).Bold()
					ui.Text(c, f.PwdLabel).FontSize(11).TextColor(tt.TextMuted).SingleLine()
				})
			})
			ui.Text(c, "This archive is encrypted. Enter its password to unpack it.").
				FontSize(12).TextColor(tt.TextMuted).Balance()
			in := ui.TextInput(c, &f.PwdValue).Password().Placeholder("Archive password").
				Label("Password").FillWidth().AutoFocus()
			if f.PwdWrong {
				ui.Text(c, "That password did not open it. Try again.").
					FontSize(11).TextColor(tt.Danger)
			}
			submit := func() {
				if f.PwdValue == "" {
					return
				}
				pth, pwd := f.PwdPath, f.PwdValue
				f.PwdOpen = false
				f.PwdValue = ""
				name := f.PwdLabel
				a.fmExtract(api.FileInfo{Name: name, Path: pth}, pwd)
			}
			if in.Submitted() {
				submit()
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "Cancel").Clicked() {
					f.PwdOpen = false
					f.PwdValue = ""
				}
				if ui.PrimaryButton(c, "Unpack").Clicked() {
					submit()
				}
			})
		})
	})
	if !open {
		f.PwdOpen = false
		f.PwdValue = ""
	}
}

// ---------- uploads ----------

// fmUploadOverlay lists the uploads on their way, over the listing's
// corner, as the web UI's transfer panel does.
func (a *app) fmUploadOverlay(c *ui.Context, p palette) {
	f := a.fmState()
	if len(f.Uploads) == 0 {
		return
	}
	tt := p.T
	ui.Box(c).Absolute().Right(20).Bottom(34).Width(300).PassThrough().Children(func() {
		ui.Column(c).Gap(6).Padding(12).Radius(10).Background(p.Card).
			Border(1, p.CardBorder).Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, 0.18)).
			Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Get("upload")).FontSize(13).TextColor(tt.Accent)
					ui.Textf(c, "Uploading %d", len(f.Uploads)).FontSize(11).Bold().Grow(1)
				})
				for _, u := range f.Uploads {
					u := u
					ui.Column(c).Gap(3).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, u.Name).FontSize(10).Grow(1).SingleLine()
							if u.Err != "" {
								ui.Text(c, "failed").FontSize(10).TextColor(tt.Danger)
							} else {
								ui.Textf(c, "%s / %s", humanSize(u.Done), humanSize(u.Total)).
									FontSize(10).TextColor(tt.TextMuted)
							}
						})
						frac := 1.0
						if u.Total > 0 {
							frac = float64(u.Done) / float64(u.Total)
						}
						col := tt.Accent
						if u.Err != "" {
							col = tt.Danger
						}
						ui.Progress(c, frac).Width(276).TextColor(col)
					})
				}
			})
	})
}
