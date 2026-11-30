package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Store persists the small amount of state the client keeps on the machine:
// the server URL, the JWT, and the chosen theme.
type Store struct {
	path string
	mu   sync.Mutex
	data persisted
}

type persisted struct {
	ServerURL string `json:"serverUrl"`
	Token     string `json:"token"`
	Theme     string `json:"theme"` // "", "light", "dark"
	Zoom      int    `json:"zoom"`  // 0 = 100%

	// the file manager's view: icons or list, the details panel, and the
	// column its listing is sorted by. FMDetails is a pointer so that a
	// client that never chose shows the details, as Finder does.
	FMGrid     bool   `json:"fmGrid"`
	FMDetails  *bool  `json:"fmDetails"`
	FMSort     string `json:"fmSort"`
	FMSortDesc bool   `json:"fmSortDesc"`

	// the desktop: where the user left each icon, and whether the widgets
	// are shown. A client that never chose shows them, as a new system
	// does.
	DeskIcons     map[string][2]float32 `json:"deskIcons"`
	DeskWidgets   *bool                 `json:"deskWidgets"`
	DeskWidgetPos map[string][4]float32 `json:"deskWidgetPos"`

	// the windows the desktop had when it was last left, in stacking
	// order, so the next launch finds them as they were. DeskServer is the
	// server they were on: another server's folders would not be there.
	DeskWindows []deskWinSaved `json:"deskWindows"`
	DeskServer  string         `json:"deskServer"`
}

// deskWinSaved is one window as the client keeps it: its app, its frame,
// and for the file manager the tabs it had open.
type deskWinSaved struct {
	App  string     `json:"app"`
	X    float32    `json:"x"`
	Y    float32    `json:"y"`
	W    float32    `json:"w"`
	H    float32    `json:"h"`
	Max   bool       `json:"max,omitempty"`
	Min   bool       `json:"min,omitempty"`
	Focus bool       `json:"focus,omitempty"`
	Prev  [4]float32 `json:"prev"` // x, y, w, h before zooming
	Tabs  []fmPlace  `json:"tabs,omitempty"`
	At    int        `json:"at,omitempty"`
}

func OpenStore() *Store {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "webos-native")
	_ = os.MkdirAll(dir, 0o755)
	s := &Store{path: filepath.Join(dir, "config.json")}
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, &s.data)
	}
	return s
}

// Get returns the persisted values.
func (s *Store) Get() persisted {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data
}

// Update changes the persisted values and writes them to disk.
func (s *Store) Update(fn func(*persisted)) {
	s.mu.Lock()
	fn(&s.data)
	b, _ := json.MarshalIndent(s.data, "", "  ")
	_ = os.WriteFile(s.path, b, 0o600)
	s.mu.Unlock()
}
