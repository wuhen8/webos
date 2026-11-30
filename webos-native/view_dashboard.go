package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

// ---------- helpers ----------

func humanSize(n int64) string {
	f := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	if f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

func humanCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

// fmtTime formats a millisecond or second epoch, and an ISO timestamp.
func timeFromUnix(sec int64) string {
	return time.Unix(sec, 0).Format("2006-01-02 15:04")
}

func timeFromUnixMilli(ms int64) string {
	return time.UnixMilli(ms).Format("2006-01-02 15:04")
}

func fmtTime(t any) string {
	switch v := t.(type) {
	case string:
		if v == "" {
			return ""
		}
		if len(v) >= 16 {
			return strings.Replace(v[:16], "T", " ", 1)
		}
		return v
	case int64:
		if v > 1e12 {
			return timeFromUnixMilli(v)
		}
		return timeFromUnix(v)
	case float64:
		return fmtTime(int64(v))
	}
	return ""
}

func card(c *ui.Context, p palette, fn func()) ui.Element {
	return ui.Column(c).Padding(16).Gap(12).Radius(12).
		Background(p.Card).Border(1, p.CardBorder).Children(fn)
}

func statTile(c *ui.Context, p palette, icon, label, value, sub string, col ui.Color) {
	card(c, p, func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(28, 28).Radius(8).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, icons.Get(icon)).FontSize(15).TextColor(col)
			})
			ui.Text(c, label).FontSize(12).TextColor(p.T.TextMuted).Grow(1).SingleLine()
		})
		ui.Text(c, value).FontSize(24).Bold().SingleLine()
		if sub != "" {
			ui.Text(c, sub).FontSize(11).TextColor(p.T.TextMuted).SingleLine()
		}
	})
}

func meterBar(c *ui.Context, p palette, frac float64, col ui.Color) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	ui.Box(c).FillWidth().Height(6).Radius(3).Background(p.Rail).Children(func() {
		ui.Box(c).WidthPercent(float32(frac) * 100).Height(6).Radius(3).Background(col)
	})
}

func getStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return ""
}

func getMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key]; ok {
		if mm, ok := v.(map[string]any); ok {
			return mm
		}
	}
	return nil
}

func getFloat(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case string:
		var f float64
		fmt.Sscanf(v, "%f", &f)
		return f
	}
	return 0
}

// ---------- dashboard ----------

func (a *app) viewDashboard(c *ui.Context, p palette) {
	t := p.T
	ui.Scroll(c).Fill().Padding(18).Children(func() {
		ui.Column(c).Gap(16).Children(func() {

			hostname := getStr(a.overview, "hostname")
			osName := getStr(a.overview, "os")
			arch := getStr(a.overview, "arch")
			if hostname == "" {
				hostname = a.hostLabel()
			}

			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, hostname).FontSize(20).Bold()
				ui.Textf(c, "%s · %s", osName, arch).FontSize(12).TextColor(t.TextMuted)
				ui.Spacer(c)
				if a.overviewAt.IsZero() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14).TextColor(t.TextMuted)
						ui.Text(c, "Loading…").FontSize(12).TextColor(t.TextMuted)
					})
				} else {
					ui.Textf(c, "Updated %s", a.overviewAt.Format("15:04:05")).FontSize(11).TextColor(t.TextMuted)
				}
			})

			cpu := getFloat(a.overview, "cpuUsage")
			mem := getMap(a.overview, "memory")
			memTotal := getFloat(mem, "total")
			memUsed := getFloat(mem, "used")
			memPct := getFloat(mem, "usagePercent")
			numCPU := getFloat(a.overview, "numCPU")
			load := ""
			if v, ok := a.overview["loadAvg"].([]any); ok && len(v) >= 3 {
				load = fmt.Sprintf("%v %v %v", v[0], v[1], v[2])
			}

			ui.Grid(c).Columns(4).Gap(12).Children(func() {
				statTile(c, p, "cpu", "CPU", fmt.Sprintf("%.0f%%", cpu),
					fmt.Sprintf("%.0f cores · load %s", numCPU, load), t.Accent)
				statTile(c, p, "memory-stick", "Memory", fmt.Sprintf("%.0f%%", memPct),
					fmt.Sprintf("%s of %s", humanSize(int64(memUsed)), humanSize(int64(memTotal))), t.Success)
				uptime := compactUptime(getInt64(a.overview, "uptimeSeconds"))
				if uptime == "" {
					uptime = getStr(a.overview, "uptime")
				}
				if uptime == "" {
					uptime = "—"
				}
				statTile(c, p, "clock", "Uptime", uptime, "since the last boot", t.Warning)
				statTile(c, p, "activity", "Containers", fmt.Sprintf("%d", len(a.containers)),
					fmt.Sprintf("%d running", a.runningContainers()), t.Accent)
			})

			// CPU + memory meters
			ui.Grid(c).Columns(2).Gap(12).Children(func() {
				card(c, p, func() {
					ui.Row(c).Children(func() {
						ui.Text(c, "Processor").FontSize(13).Bold().Grow(1)
						ui.Textf(c, "%.1f%%", cpu).FontSize(13).Bold().TextColor(t.Accent)
					})
					meterBar(c, p, cpu/100, t.Accent)
					ui.Textf(c, "Load average %s", load).FontSize(11).TextColor(t.TextMuted)
				})
				card(c, p, func() {
					ui.Row(c).Children(func() {
						ui.Text(c, "Memory").FontSize(13).Bold().Grow(1)
						ui.Textf(c, "%.1f%%", memPct).FontSize(13).Bold().TextColor(t.Success)
					})
					meterBar(c, p, memPct/100, t.Success)
					swap := getFloat(mem, "swapTotal")
					if swap > 0 {
						ui.Textf(c, "%s used of %s · swap %s", humanSize(int64(memUsed)),
							humanSize(int64(memTotal)), humanSize(int64(swap))).FontSize(11).TextColor(t.TextMuted)
					} else {
						ui.Textf(c, "%s used of %s", humanSize(int64(memUsed)), humanSize(int64(memTotal))).
							FontSize(11).TextColor(t.TextMuted)
					}
				})
			})

			// disks
			if disks, ok := a.overview["disks"].([]any); ok && len(disks) > 0 {
				card(c, p, func() {
					ui.Text(c, "Disks").FontSize(13).Bold()
					for _, d := range disks {
						dm, _ := d.(map[string]any)
						if dm == nil {
							continue
						}
						mp := getStr(dm, "mountPoint")
						dev := getStr(dm, "device")
						pct := getFloat(dm, "usePercent")
						col := t.Success
						if pct >= 90 {
							col = t.Danger
						} else if pct >= 75 {
							col = t.Warning
						}
						ui.Column(c).Gap(4).Children(func() {
							ui.Row(c).Gap(8).Children(func() {
								ui.Icon(c, icons.Get("hard-drive")).FontSize(13).TextColor(t.TextMuted)
								ui.Text(c, mp).FontSize(12).Bold().SingleLine().Grow(1)
								ui.Textf(c, "%s / %s", humanSize(getInt64(dm, "used")), humanSize(getInt64(dm, "size"))).
									FontSize(11).TextColor(t.TextMuted)
								ui.Text(c, dev).FontSize(10).TextColor(t.TextMuted).SingleLine()
							})
							meterBar(c, p, pct/100, col)
						})
					}
				})
			}

			// tasks summary
			ui.Grid(c).Columns(2).Gap(12).Children(func() {
				card(c, p, func() {
					ui.Text(c, "Recent tasks").FontSize(13).Bold()
					if len(a.tasks) == 0 {
						ui.Text(c, "No background jobs right now.").FontSize(12).TextColor(t.TextMuted)
					}
					n := len(a.tasks)
					if n > 4 {
						n = 4
					}
					for _, task := range a.tasks[:n] {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.Get(taskIcon(task.Status))).FontSize(13).TextColor(taskColor(t, task.Status))
							ui.Text(c, task.Title).FontSize(12).Grow(1).SingleLine()
							ui.Textf(c, "%.0f%%", task.Progress*100).FontSize(11).TextColor(t.TextMuted)
						})
					}
				})
				card(c, p, func() {
					ui.Text(c, "Storage").FontSize(13).Bold()
					for _, n := range a.nodes {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.Get("database")).FontSize(13).TextColor(t.TextMuted)
							ui.Text(c, n.Name).FontSize(12).Grow(1).SingleLine()
							ui.Badge(c, strings.ToUpper(n.Type))
						})
					}
					if len(a.nodes) == 0 {
						ui.Text(c, "No storage nodes.").FontSize(12).TextColor(t.TextMuted)
					}
				})
			})
		})
	})
}

func getInt64(m map[string]any, key string) int64 { return int64(getFloat(m, key)) }

// compactUptime renders seconds as a short "20d 22h" style value, so the
// stat tile never truncates.
func compactUptime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	days := sec / 86400
	hours := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	switch {
	case days > 0:
		if hours > 0 {
			return fmt.Sprintf("%dd %dh", days, hours)
		}
		return fmt.Sprintf("%dd", days)
	case hours > 0:
		if mins > 0 {
			return fmt.Sprintf("%dh %dm", hours, mins)
		}
		return fmt.Sprintf("%dh", hours)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

func (a *app) runningContainers() int {
	n := 0
	for _, ct := range a.containers {
		if ct.State == "running" {
			n++
		}
	}
	return n
}

func taskIcon(status string) string {
	switch status {
	case "success":
		return "circle-check"
	case "failed":
		return "circle-x"
	case "running":
		return "loader"
	}
	return "clock"
}

func taskColor(t *ui.Theme, status string) ui.Color {
	switch status {
	case "success":
		return t.Success
	case "failed":
		return t.Danger
	case "running":
		return t.Accent
	}
	return t.TextMuted
}

// ---------- tasks ----------

func (a *app) viewTasks(c *ui.Context, p palette) {
	t := p.T
	ui.Scroll(c).Fill().Padding(18).Children(func() {
		ui.Column(c).Gap(12).Children(func() {
			if len(a.tasks) == 0 {
				emptyState(c, p, "activity", "No background tasks",
					"Uploads, extracts, pulls and other long jobs run by the server appear here.")
			}
			for i := range a.tasks {
				task := a.tasks[i]
				card(c, p, func() {
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.Get(taskIcon(task.Status))).FontSize(16).TextColor(taskColor(t, task.Status))
						ui.Column(c).Gap(2).Grow(1).Children(func() {
							ui.Text(c, task.Title).FontSize(13).Bold().SingleLine()
							sub := task.Message
							if sub == "" {
								sub = task.Status
							}
							ui.Text(c, sub).FontSize(11).TextColor(t.TextMuted).SingleLine()
						})
						ui.Textf(c, "%.0f%%", task.Progress*100).FontSize(12).TextColor(t.TextMuted)
						if task.Status == "running" || task.Status == "pending" {
							ui.Button(c, "Cancel").OnClick(func() { a.cancelTask(task.ID) })
						}
					})
					if task.Status == "running" {
						meterBar(c, p, task.Progress, t.Accent)
					}
				})
			}
		})
	})
}

func emptyState(c *ui.Context, p palette, icon, title, body string) {
	ui.Column(c).Fill().Center().Gap(10).Padding(40).Children(func() {
		ui.Box(c).Size(52, 52).Radius(16).Background(p.AccentSoft).Center().Children(func() {
			ui.Icon(c, icons.Get(icon)).FontSize(26).TextColor(p.T.Accent)
		})
		ui.Text(c, title).FontSize(15).Bold()
		ui.Text(c, body).FontSize(12).TextColor(p.T.TextMuted).MaxWidth(360).TextAlign(ui.Center).Balance()
	})
}

// ---------- settings ----------

func (a *app) viewSettings(c *ui.Context, p palette) {
	t := p.T
	ui.Scroll(c).Fill().Padding(18).Children(func() {
		ui.Column(c).Gap(16).MaxWidth(720).Children(func() {

			card(c, p, func() {
				ui.Text(c, "Connection").FontSize(14).Bold()
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Get("server")).FontSize(16).TextColor(t.TextMuted)
					ui.Column(c).Gap(1).Grow(1).Children(func() {
						ui.Text(c, a.hostLabel()).FontSize(13).Bold()
						st := a.client.State()
						status := "Connected"
						col := t.Success
						if !st.Authorized {
							status = "Reconnecting…"
							col = t.Warning
						}
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(7, 7).Radius(4).Background(col)
							ui.Text(c, status).FontSize(11).TextColor(t.TextMuted)
						})
					})
					ui.Button(c, "Sign out").OnClick(func() { a.logout() })
				})
			})

			card(c, p, func() {
				ui.Text(c, "Appearance").FontSize(14).Bold()
				dark := a.dark
				ui.Checkbox(c, &dark, "Dark theme").OnChange(func() {
					a.dark = dark
					a.store.Update(func(pd *persisted) {
						if dark {
							pd.Theme = "dark"
						} else {
							pd.Theme = "light"
						}
					})
				})
				ui.Text(c, "The client follows the theme you pick here; the web UI keeps its own settings.").
					FontSize(11).TextColor(t.TextMuted)
			})

			card(c, p, func() {
				ui.Text(c, "About").FontSize(14).Bold()
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(38, 38).Radius(10).
						Gradient(ui.Hex("#6366f1"), ui.Hex("#8b5cf6"), 135).Center().Children(func() {
						ui.Icon(c, icons.Get("monitor")).Size(20, 20).TextColor(ui.Hex("#ffffff"))
					})
					ui.Column(c).Gap(1).Children(func() {
						ui.Text(c, "WebOS Desktop").FontSize(13).Bold()
						ui.Text(c, "Native client · MyGo + Go").FontSize(11).TextColor(t.TextMuted)
					})
				})
				ui.Text(c, "This is a native desktop client for a WebOS server. It speaks the same JSON-RPC API as the web UI, over one WebSocket, and downloads files over HTTP.").
					FontSize(11).TextColor(t.TextMuted).Balance()
			})
		})
	})
}

// sortedFiles sorts directories first, then names.
func sortedFiles(files []api.FileInfo) []api.FileInfo {
	out := append([]api.FileInfo(nil), files...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}
