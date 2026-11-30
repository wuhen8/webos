package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

var dockerChannels = []string{
	"sub.docker_containers", "sub.docker_images", "sub.docker_compose",
	"sub.docker_networks", "sub.docker_volumes",
}

func (a *app) viewDocker(c *ui.Context, p palette) {
	t := p.T
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(10, 14).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Segmented(c, &a.dockerTab, "Containers", "Images", "Compose", "Networks", "Volumes")
			ui.Spacer(c)
			if !a.dockerOK {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Get("triangle-alert")).FontSize(13).TextColor(t.Warning)
					ui.Text(c, "Docker is not available on the server").FontSize(11).TextColor(t.Warning)
				})
			}
		})
		ui.Divider(c).Background(p.SidebarLine)
		ui.Box(c).Grow(1).Children(func() {
			switch a.dockerTab {
			case 0:
				a.viewContainers(c, p)
			case 1:
				a.viewImages(c, p)
			case 2:
				a.viewCompose(c, p)
			case 3:
				a.viewNetworks(c, p)
			case 4:
				a.viewVolumes(c, p)
			}
		})
	})
}

func (a *app) viewContainers(c *ui.Context, p palette) {
	t := p.T
	if len(a.containers) == 0 {
		emptyState(c, p, "container", "No containers",
			"Start one with docker run, or deploy a Compose project from the web UI.")
		return
	}
	ui.List(c, nil, len(a.containers), func(i int) {
		ct := a.containers[i]
		running := ct.State == "running"
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(10, 14).Radius(8)
		row.Focusable()
		if row.Hovered() {
			row.Background(p.Hover)
		}
		row.Children(func() {
			ui.Box(c).Size(30, 30).Radius(8).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, icons.Get("container")).FontSize(16).TextColor(t.Accent)
			})
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, ct.Name).FontSize(13).Bold().SingleLine()
					stateColor := t.TextMuted
					if running {
						stateColor = t.Success
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(stateColor)
					ui.Text(c, ct.State).FontSize(11).TextColor(stateColor)
				})
				ui.Textf(c, "%s · %s", ct.Image, ct.Status).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			if running {
				ui.Column(c).Gap(3).Width(150).Children(func() {
					ui.Row(c).Gap(4).Children(func() {
						ui.Text(c, "CPU").FontSize(10).TextColor(t.TextMuted)
						ui.Textf(c, "%.1f%%", ct.CPUPercent).FontSize(10)
					})
					meterBar(c, p, ct.CPUPercent/100, t.Accent)
					ui.Textf(c, "Mem %s", humanSize(int64(ct.MemUsage))).FontSize(10).TextColor(t.TextMuted)
				})
			}
			ui.Row(c).Gap(4).Children(func() {
				if running {
					iconBtn(c, "stop", "Stop", func() { a.containerAction("stop", ct.ID) })
					iconBtn(c, "rotate-cw", "Restart", func() { a.containerAction("restart", ct.ID) })
				} else {
					iconBtn(c, "play", "Start", func() { a.containerAction("start", ct.ID) })
				}
				iconBtn(c, "terminal", "Logs", func() { a.openLogs(ct.ID, ct.Name) })
				iconBtn(c, "trash-2", "Remove", func() {
					a.confirm = confirmState{
						Open: true, Title: "Remove " + ct.Name + "?",
						Message: "The container is removed with docker rm -f.",
						Action:  func() { a.containerRemove(ct.ID) },
					}
				})
			})
		})
	}).Grow(1)
}

func (a *app) viewImages(c *ui.Context, p palette) {
	t := p.T
	if len(a.images) == 0 {
		emptyState(c, p, "layers", "No images", "Pull an image to see it here.")
		return
	}
	ui.List(c, nil, len(a.images), func(i int) {
		img := a.images[i]
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(10, 14).Radius(8)
		row.Focusable()
		if row.Hovered() {
			row.Background(p.Hover)
		}
		imgName := img.Repository
		if img.Tag != "" && img.Tag != "<none>" {
			imgName += ":" + img.Tag
		}
		row.Children(func() {
			ui.Box(c).Size(30, 30).Radius(8).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, icons.Get("layers")).FontSize(16).TextColor(t.Accent)
			})
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, imgName).FontSize(13).Bold().SingleLine()
				ui.Textf(c, "%s · %s", img.ShortID, humanSize(img.Size)).FontSize(11).TextColor(t.TextMuted)
			})
			iconBtn(c, "download", "Pull latest", func() { a.pullImage(imgName) })
			iconBtn(c, "trash-2", "Remove", func() {
				a.confirm = confirmState{Open: true, Title: "Remove image?",
					Message: img.Repository + ":" + img.Tag + " is deleted from the server.",
					Action:  func() { a.imageRemove(img.ID) }}
			})
		})
	}).Grow(1)
}

func (a *app) viewCompose(c *ui.Context, p palette) {
	t := p.T
	if len(a.compose) == 0 {
		emptyState(c, p, "package", "No Compose projects",
			"Create one from the web UI, or drop a docker-compose.yml under the compose directory.")
		return
	}
	ui.List(c, nil, len(a.compose), func(i int) {
		pr := a.compose[i]
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(10, 14).Radius(8)
		row.Focusable()
		if row.Hovered() {
			row.Background(p.Hover)
		}
		row.Children(func() {
			ui.Box(c).Size(30, 30).Radius(8).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, icons.Get("package")).FontSize(16).TextColor(t.Accent)
			})
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, pr.Name).FontSize(13).Bold().SingleLine()
				ui.Textf(c, "%s · %s", pr.Status, pr.ProjectDir).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			iconBtn(c, "play", "Up", func() { a.composeAction("up", pr.ProjectDir) })
			iconBtn(c, "stop", "Down", func() { a.composeAction("down", pr.ProjectDir) })
			iconBtn(c, "rotate-cw", "Restart", func() { a.composeAction("restart", pr.ProjectDir) })
			iconBtn(c, "terminal", "Logs", func() { a.openComposeLogs(pr.ProjectDir, pr.Name) })
		})
	}).Grow(1)
}

func (a *app) viewNetworks(c *ui.Context, p palette) {
	t := p.T
	if len(a.networks) == 0 {
		emptyState(c, p, "network", "No networks", "Networks created on the server appear here.")
		return
	}
	ui.List(c, nil, len(a.networks), func(i int) {
		n := a.networks[i]
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(10, 14).Radius(8)
		row.Focusable()
		if row.Hovered() {
			row.Background(p.Hover)
		}
		row.Children(func() {
			ui.Icon(c, icons.Get("network")).FontSize(16).TextColor(t.Accent)
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, n.Name).FontSize(13).Bold().SingleLine()
				ui.Textf(c, "%s · %s · %d containers", n.Driver, n.Subnet, n.Containers).
					FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			iconBtn(c, "trash-2", "Remove", func() {
				a.confirm = confirmState{Open: true, Title: "Remove network " + n.Name + "?",
					Message: "Containers must be disconnected first.",
					Action:  func() { a.networkRemove(n.ID) }}
			})
		})
	}).Grow(1)
}

func (a *app) viewVolumes(c *ui.Context, p palette) {
	t := p.T
	if len(a.volumes) == 0 {
		emptyState(c, p, "database", "No volumes", "Volumes created on the server appear here.")
		return
	}
	ui.List(c, nil, len(a.volumes), func(i int) {
		v := a.volumes[i]
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(10, 14).Radius(8)
		row.Focusable()
		if row.Hovered() {
			row.Background(p.Hover)
		}
		row.Children(func() {
			ui.Icon(c, icons.Get("database")).FontSize(16).TextColor(t.Accent)
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, v.Name).FontSize(13).Bold().SingleLine()
				ui.Textf(c, "%s · %s", v.Driver, v.Mountpoint).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
			iconBtn(c, "trash-2", "Remove", func() {
				a.confirm = confirmState{Open: true, Title: "Remove volume " + v.Name + "?",
					Message: "Its data is deleted from the server.",
					Action:  func() { a.volumeRemove(v.Name) }}
			})
		})
	}).Grow(1)
}

func iconBtn(c *ui.Context, icon, tip string, fn func()) {
	if ui.Button(c, "").Label(tip).Tooltip(tip).Children(func() {
		ui.Icon(c, icons.Get(icon)).FontSize(14)
	}).Clicked() {
		fn()
	}
}

// viewLogs shows a container or compose log in an overlay.
func (a *app) viewLogs(c *ui.Context, p palette) {
	t := p.T
	open := a.dockerLogsID != ""
	ui.Modal(c, &open, func() {
		ui.Column(c).WidthPercent(80).MaxWidth(1000).HeightPercent(75).Padding(16).Gap(10).
			Radius(12).Background(p.Card).Border(1, p.CardBorder).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Get("terminal")).FontSize(15).TextColor(t.TextMuted)
				ui.Text(c, a.dockerLogsTitle).FontSize(14).Bold().Grow(1).SingleLine()
				if ui.Button(c, "Refresh").Clicked() {
					a.refreshLogs()
				}
				if ui.Button(c, "Close").Clicked() {
					a.dockerLogsID = ""
				}
			})
			ui.Scroll(c).Grow(1).Padding(12).Radius(8).Background(p.Code).Border(1, p.CodeBorder).Children(func() {
				ui.Text(c, a.dockerLogs).Font("monospace").FontSize(11).Selectable()
			})
		})
	})
	if !open {
		a.dockerLogsID = ""
	}
}

// ---------- actions ----------

func (a *app) containerAction(action, id string) {
	cmd := fmt.Sprintf("docker %s %s", action, id)
	go func() {
		if err := a.api.Exec(cmd, true, "Container "+action, dockerChannels); err != nil {
			a.notify("Docker: "+err.Error(), "error")
			return
		}
		a.notify("docker "+action+" requested", "info")
	}()
}

func (a *app) containerRemove(id string) {
	go func() {
		if err := a.api.Exec("docker rm -f "+id, true, "Remove container", dockerChannels); err != nil {
			a.notify("Docker: "+err.Error(), "error")
			return
		}
		a.notify("Container removed", "success")
	}()
}

func (a *app) imageRemove(id string) {
	go func() {
		if err := a.api.Exec("docker rmi -f "+id, true, "Remove image", dockerChannels); err != nil {
			a.notify("Docker: "+err.Error(), "error")
			return
		}
		a.notify("Image removed", "success")
	}()
}

func (a *app) pullImage(name string) {
	go func() {
		if err := a.client.Notify("docker.pull", map[string]any{"name": name}); err != nil {
			a.notify("Pull failed: "+err.Error(), "error")
			return
		}
		a.notify("Pulling "+name, "info")
	}()
}

func (a *app) composeAction(action, dir string) {
	cmd := fmt.Sprintf("docker compose -f %s/docker-compose.yml %s -d", shellQuote(dir), action)
	if action == "restart" {
		cmd = fmt.Sprintf("docker compose -f %s/docker-compose.yml restart", shellQuote(dir))
	}
	go func() {
		if err := a.api.Exec(cmd, true, "Compose "+action, dockerChannels); err != nil {
			a.notify("Compose: "+err.Error(), "error")
			return
		}
		a.notify("Compose "+action+" requested", "info")
	}()
}

func (a *app) networkRemove(id string) {
	go func() {
		if err := a.api.Exec("docker network rm "+id, true, "Remove network", dockerChannels); err != nil {
			a.notify("Docker: "+err.Error(), "error")
			return
		}
		a.notify("Network removed", "success")
	}()
}

func (a *app) volumeRemove(name string) {
	go func() {
		if err := a.api.Exec("docker volume rm "+name, true, "Remove volume", dockerChannels); err != nil {
			a.notify("Docker: "+err.Error(), "error")
			return
		}
		a.notify("Volume removed", "success")
	}()
}

func (a *app) openLogs(id, title string) {
	a.dockerLogsID = id
	a.dockerLogsTitle = title
	a.dockerLogs = "Loading…"
	go func() {
		logs, err := a.api.ContainerLogs(id, "500")
		a.win.Update(func() {
			if err != nil {
				a.dockerLogs = "Failed to load logs: " + err.Error()
			} else {
				a.dockerLogs = logs
			}
		})
	}()
}

func (a *app) openComposeLogs(dir, title string) {
	a.dockerLogsID = "compose:" + dir
	a.dockerLogsTitle = title + " logs"
	a.dockerLogs = "Loading…"
	go func() {
		var out struct {
			Logs string `json:"logs"`
		}
		err := a.client.Call("docker.compose_logs", map[string]any{"projectDir": dir, "tail": "500"}, &out)
		a.win.Update(func() {
			if err != nil {
				a.dockerLogs = "Failed to load logs: " + err.Error()
			} else {
				a.dockerLogs = out.Logs
			}
		})
	}()
}

func (a *app) refreshLogs() {
	id := a.dockerLogsID
	if strings.HasPrefix(id, "compose:") {
		a.openComposeLogs(strings.TrimPrefix(id, "compose:"), strings.TrimSuffix(a.dockerLogsTitle, " logs"))
		return
	}
	if id != "" {
		a.openLogs(id, a.dockerLogsTitle)
	}
}

func (a *app) loadDocker() {
	go func() {
		ok, err := a.api.DockerCheck()
		if err != nil {
			return
		}
		a.win.Update(func() { a.dockerOK = ok })
	}()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var _ = api.Container{}
