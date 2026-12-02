package service

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"webos-backend/internal/database"
)

var procTestDBOnce sync.Once

func setupProcTestEnv(t *testing.T) string {
	t.Helper()

	dataDir := filepath.Join(os.TempDir(), "webos-proc-tests")
	procTestDBOnce.Do(func() {
		_ = os.RemoveAll(dataDir)
		if err := os.MkdirAll(dataDir, 0755); err != nil {
			t.Fatalf("mkdir dataDir failed: %v", err)
		}
		if err := os.Setenv("WEBOS_DATA_DIR", dataDir); err != nil {
			t.Fatalf("setenv failed: %v", err)
		}
		if err := database.Init(dataDir); err != nil {
			t.Fatalf("database.Init failed: %v", err)
		}
	})
	_ = os.Setenv("WEBOS_DATA_DIR", dataDir)
	return dataDir
}

func createTestZip(t *testing.T, zipPath string, files map[string]string) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip failed: %v", err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create entry %s failed: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write entry %s failed: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close failed: %v", err)
	}
}

func TestBinaryZipInstallStartStopRestartLogsAndDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test binary requires unix")
	}
	dataDir := setupProcTestEnv(t)
	pm := GetProcManager()

	const appID = "test-daemon-bin"
	defer func() {
		pm.Remove(appID)
		_ = UninstallWebApp(appID)
		_ = database.DeleteAppAPIToken(appID)
	}()

	zipPath := filepath.Join(dataDir, "test-daemon.zip")
	manifestJSON := `{
		"id": "test-daemon-bin",
		"name": "Test Daemon",
		"version": "1.0.0",
		"exec": "run.sh",
		"background": true,
		"restartPolicy": "on-failure",
		"restartSec": 1,
		"configSchema": [
			{"key": "bot_token", "label": "Token", "type": "text", "default": "default-tok"}
		]
	}`
	script := `#!/bin/sh
echo "BOOT:$WEBOS_APP_ID:$WEBOS_CFG_BOT_TOKEN:$WEBOS_API_TOKEN"
echo "WS:$WEBOS_WS_URL" >&2
if [ -f "$WEBOS_DATA_DIR/fail_once" ]; then
  rm -f "$WEBOS_DATA_DIR/fail_once"
  echo "simulating crash" >&2
  exit 1
fi
while true; do
  sleep 1
done
`
	createTestZip(t, zipPath, map[string]string{
		"manifest.json": manifestJSON,
		"run.sh":        script,
	})

	manifest, err := InstallWebAppFromZip(zipPath)
	if err != nil {
		t.Fatalf("InstallWebAppFromZip failed: %v", err)
	}
	if manifest.Exec != "run.sh" {
		t.Fatalf("unexpected exec: %q", manifest.Exec)
	}

	// Put a marker in data/ and verify re-installing zip preserves data/
	appDataDir := filepath.Join(GetWebAppsDir(), appID, "data")
	if err := os.MkdirAll(appDataDir, 0755); err != nil {
		t.Fatalf("mkdir appDataDir failed: %v", err)
	}
	keepFile := filepath.Join(appDataDir, "keep.txt")
	if err := os.WriteFile(keepFile, []byte("persist"), 0644); err != nil {
		t.Fatalf("write keepFile failed: %v", err)
	}
	if _, err := InstallWebAppFromZip(zipPath); err != nil {
		t.Fatalf("re-install zip failed: %v", err)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("expected data/keep.txt to survive zip upgrade: %v", err)
	}

	// Start the binary
	if err := pm.Start(appID); err != nil {
		t.Fatalf("ProcManager.Start failed: %v", err)
	}

	st, err := pm.Status(appID)
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if st.State != ProcRunning || st.ActiveState != "active" || st.PID <= 0 {
		t.Fatalf("expected running process with valid PID, got %+v", st)
	}
	firstPID := st.PID

	// Wait briefly for stdout/stderr logs to flush
	var logText string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		lines, _, err := pm.GetLogs(appID, 50)
		if err != nil {
			t.Fatalf("GetLogs failed: %v", err)
		}
		var sb strings.Builder
		for _, l := range lines {
			sb.WriteString(l.Message)
			sb.WriteByte('\n')
		}
		logText = sb.String()
		if strings.Contains(logText, "BOOT:test-daemon-bin:default-tok:") && strings.Contains(logText, "WS:ws://127.0.0.1:") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(logText, "BOOT:test-daemon-bin:default-tok:") {
		t.Fatalf("expected env injection logs, got:\n%s", logText)
	}

	// Verify config.json was generated in data dir
	cfgRaw, err := os.ReadFile(filepath.Join(appDataDir, "config.json"))
	if err != nil {
		t.Fatalf("expected config.json to be written: %v", err)
	}
	var cfgMap map[string]interface{}
	if err := json.Unmarshal(cfgRaw, &cfgMap); err != nil || cfgMap["bot_token"] != "default-tok" {
		t.Fatalf("unexpected config.json content: %s", string(cfgRaw))
	}

	// Enable/Disable autostart should not stop running process
	if err := pm.Disable(appID); err != nil {
		t.Fatalf("Disable failed: %v", err)
	}
	stAfterDisable, err := pm.Status(appID)
	if err != nil || stAfterDisable.State != ProcRunning || stAfterDisable.Autostart {
		t.Fatalf("expected running with autostart=false after Disable, got %+v (err=%v)", stAfterDisable, err)
	}
	if err := pm.Enable(appID); err != nil {
		t.Fatalf("Enable failed: %v", err)
	}

	// Restart should produce a new PID
	if err := pm.Restart(appID); err != nil {
		t.Fatalf("Restart failed: %v", err)
	}
	stAfterRestart, err := pm.Status(appID)
	if err != nil || stAfterRestart.State != ProcRunning || stAfterRestart.PID == 0 || stAfterRestart.PID == firstPID {
		t.Fatalf("expected new PID after restart (old=%d), got %+v (err=%v)", firstPID, stAfterRestart, err)
	}

	// Verify List() includes the service
	list := pm.List()
	found := false
	for _, item := range list {
		if item.AppID == appID && item.State == ProcRunning {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected %s in ProcManager.List(), got %+v", appID, list)
	}

	// Stop cleanly
	if err := pm.Stop(appID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	stStopped, err := pm.Status(appID)
	if err != nil || stStopped.State != ProcStopped || stStopped.PID != 0 {
		t.Fatalf("expected stopped status, got %+v (err=%v)", stStopped, err)
	}

	// Trigger failure + verify daemon auto-restart
	if err := os.WriteFile(filepath.Join(appDataDir, "fail_once"), []byte("1"), 0644); err != nil {
		t.Fatalf("write fail_once failed: %v", err)
	}
	if err := pm.Start(appID); err != nil {
		t.Fatalf("Start for daemon recovery test failed: %v", err)
	}

	recoverDeadline := time.Now().Add(5 * time.Second)
	recovered := false
	for time.Now().Before(recoverDeadline) {
		stNow, err := pm.Status(appID)
		if err == nil && stNow.State == ProcRunning && stNow.RestartCount >= 1 && stNow.PID > 0 {
			recovered = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !recovered {
		stNow, _ := pm.Status(appID)
		t.Fatalf("expected daemon to auto-restart after failure, current status: %+v", stNow)
	}

	if err := pm.Stop(appID); err != nil {
		t.Fatalf("final Stop failed: %v", err)
	}
}
