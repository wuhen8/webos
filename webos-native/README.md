# WebOS native client

A desktop client for a WebOS server, written in Go with
[MyGo](https://github.com/egoist/mygo)'s native UI. It talks to the same HTTP
and JSON-RPC WebSocket API the web UI uses, and leaves the server exactly as it
is: the server keeps serving its built-in web desktop.

## Run it

```sh
cd webos-native
go run .
```

Sign in with the server's address (default `http://localhost:8080`) and its
password. The address, token and theme are kept in the user config directory
(`~/.config/webos-native/config.json` on Linux).

## What it does

The client is a desktop, not a page: every app opens in its own window, and
windows are moved, resized, stacked, minimised to the dock and closed the way
an operating system's are.

| App          | Backend API                                     |
| ------------ | ----------------------------------------------- |
| Files        | `fs.*`, `storage.*` — browse, edit, upload, download |
| Terminal     | `terminal.open/input/resize/close` over a real pty |
| Containers   | `docker.*` — containers, images, compose, logs  |
| Assistant    | `chat.*` — streaming replies                    |
| Activity     | `tasks.*`, `sub.tasks`                          |
| System       | `overview`, `processes`, `sub.overview`         |
| Settings     | connection and appearance                       |
| Web desktop  | the server's own web UI in an embedded web view |

### The desktop

- **Windows** — drag by the title bar, resize from any edge, double-click the
  title bar to zoom, minimise to the dock, and focus follows the click.
- **Dock** — every app, the Launchpad first and the trash last, with
  magnification on hover.
- **Desktop icons** — `~/Desktop` shown as icons: drag to arrange (the layout
  is remembered), marquee-select, rename inline, new folder, cut/copy/paste,
  open with a double click.
- **Widgets** — clock, load and network, placed on the desktop.
- **Sessions** — the desktop comes back as it was left: the windows, their
  frames, which were zoomed or minimized, and the folders and tabs each file
  manager had open.
- **Launcher** — `⌘Space` / `Ctrl+Space` opens **Spotlight**: a search over the
  apps, the home folder (the server's index first, a walk of the tree when the
  server has none) and the system's own actions. `F4` opens the **Launchpad**,
  a grid of every app.

### The file manager

Tabs, a places rail, grid and list views, sortable columns, a details panel, an
inline rename, and a status bar — one window per folder, as many as wanted.

The context menus carry the server's full range of actions: open, open with,
copy/cut/paste, duplicate, rename, compress and extract, **upload files**,
**upload a folder**, **download**, **download several at once**, **download
from a URL**, **share a link**, **copy a link**, **offline download**, delete
(to the server's trash) and restore.

The **Web desktop** section is offered only where MyGo can embed a web view. It
loads the server's page and seeds `fm_token` in `localStorage` before the page's
scripts run, so the embedded page is already signed in. Everywhere else the
client is pure native UI.

## Build a distributable

```sh
mygo build            # writes to dist/
```

`mygo.json` holds the app metadata (name, bundle identifier, version, icon at
`resources/icon.png`).

## Development captures

Set `WEBOS_QA_DIR` to have the client sign in, visit every app, save a
screenshot of each and quit. Set `WEBOS_QA_FM` as well to also walk the file
manager's places and views:

```sh
WEBOS_QA_DIR=/tmp/shots \
WEBOS_QA_SERVER=http://localhost:18081 \
WEBOS_QA_PASSWORD=secret \
WEBOS_QA_FM=1 \
go run .
```

On a headless machine, run it under Xvfb with MyGo's CPU renderer:

```sh
Xvfb :99 -screen 0 1280x800x24 &
DISPLAY=:99 MYGO_RENDERER=cpu WEBOS_QA_DIR=/tmp/shots go run .
```

The captures are `01-login.png`, `02-desktop.png`, then one per app
(`03-files.png` … `10-web.png`), `11-desktop-dark.png`, the launcher's two faces
`12-spotlight.png`, `13-spotlight-query.png` and `14-launchpad.png`,
`15-desktop-restored.png` (a desktop saved and opened again), and with
`WEBOS_QA_FM` the file manager set `20-fm-home.png` … `32-fm-deep-search.png`.
MyGo's window capture draws only native content, so `10b-webview.png` is
captured from the web view itself.

## Layout

```
main.go             entry point, window, menu
app.go              app state and shared helpers
actions.go          session start, logout, theme
store.go            the state kept on the machine
theme.go            light and dark palettes
httpfiles.go        multipart upload and download over HTTP
desktop.go          the window manager: windows, focus, z-order, dock
desk_session.go     the desktop's memory: saved windows, restored on launch
view_desktop.go     the desktop: wall, top bar, dock, widgets, windows
view_desktop_icons.go  the icons of ~/Desktop
view_launcher.go    the Launchpad and Spotlight
view_shell.go       login
view_dashboard.go   the system and activity apps
view_files.go       file browser: toolbar, tabs, list, icons, details
fm.go               file browser state, navigation, sorting, search
fm_actions.go       file browser actions: open, clipboard, trash, uploads
view_trash.go       the server's trash
view_terminal.go    terminal and embedded web view
view_docker.go      containers
view_chat.go        assistant
view_overlays.go    editor, preview, logs, toasts, confirm, share, offline
internal/rpc        JSON-RPC WebSocket client
internal/api        typed wrappers over the RPC methods
internal/icons      icon set
qa.go               development screenshot driver
```
