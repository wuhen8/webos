package service

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"webos-backend/internal/config"
	"webos-backend/internal/database"
)

// ProcState represents the lifecycle state of a managed external binary service.
type ProcState string

const (
	ProcRunning    ProcState = "running"
	ProcStarting   ProcState = "starting"
	ProcRestarting ProcState = "restarting"
	ProcStopping   ProcState = "stopping"
	ProcStopped    ProcState = "stopped"
	ProcFailed     ProcState = "failed"
)

const (
	maxProcLogLines   = 500
	maxProcLogBytes   = 5 << 20 // 5MB per log file before rotation
	defaultRestartSec = 2
	maxBackoffSec     = 60
	healthyRunWindow  = 30 * time.Second
	stopGraceTimeout  = 5 * time.Second
)

// ProcInfo holds systemd-style status metadata for a managed external binary process.
type ProcInfo struct {
	AppID         string    `json:"appId"`
	Name          string    `json:"name"`
	State         ProcState `json:"state"`
	ActiveState   string    `json:"activeState"`
	SubState      string    `json:"subState"`
	PID           int       `json:"pid"`
	Memory        int64     `json:"memory"`
	UptimeSec     int64     `json:"uptimeSec"`
	StartedAt     int64     `json:"startedAt,omitempty"`
	StoppedAt     int64     `json:"stoppedAt,omitempty"`
	NextRestartAt int64     `json:"nextRestartAt,omitempty"`
	RestartCount  int       `json:"restartCount"`
	RestartPolicy string    `json:"restartPolicy"`
	RestartSec    int       `json:"restartSec"`
	LastExitCode  int       `json:"lastExitCode"`
	Error         string    `json:"error,omitempty"`
	Autostart     bool      `json:"autostart"`
	ExecPath      string    `json:"execPath,omitempty"`
	HTTPPort      int       `json:"httpPort,omitempty"`
}

// ProcLogLine represents a single captured log line from a managed service.
type ProcLogLine struct {
	Timestamp int64  `json:"timestamp"`
	Stream    string `json:"stream"` // stdout | stderr | system
	Message   string `json:"message"`
}

type managedProc struct {
	mu            sync.Mutex
	appID         string
	name          string
	execPath      string
	state         ProcState
	pid           int
	startedAt     int64
	stoppedAt     int64
	nextRestartAt int64
	restartCount  int
	failStreak    int
	restartPolicy string
	restartSec    int
	lastExitCode  int
	lastError     string
	lastStderr    string
	httpPort      int

	gen           uint64
	stopRequested bool
	stopCh        chan struct{}
	cmd           *exec.Cmd
	waitDone      chan error

	logMu sync.Mutex
	logs  []ProcLogLine
}

// ProcManager supervises external binary services with systemd-like lifecycle & auto-restart.
type ProcManager struct {
	mu     sync.RWMutex
	procs  map[string]*managedProc
	closed bool
}

var (
	globalProcManager *ProcManager
	procMgrOnce       sync.Once
)

// GetProcManager returns the global external binary process supervisor.
func GetProcManager() *ProcManager {
	procMgrOnce.Do(func() {
		globalProcManager = &ProcManager{
			procs: make(map[string]*managedProc),
		}
	})
	return globalProcManager
}

// HasExecutable reports whether an app manifest declares an external executable binary.
func HasExecutable(execName string, binaries map[string]string) bool {
	if strings.TrimSpace(execName) != "" {
		return true
	}
	for _, v := range binaries {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func selectBinaryCandidate(execName string, binaries map[string]string) string {
	if len(binaries) > 0 {
		platformArch := runtime.GOOS + "-" + runtime.GOARCH
		if v := strings.TrimSpace(binaries[platformArch]); v != "" {
			return v
		}
		if v := strings.TrimSpace(binaries[runtime.GOOS]); v != "" {
			return v
		}
	}
	return strings.TrimSpace(execName)
}

// ResolveAppBinary resolves and validates the executable path inside appDir.
func ResolveAppBinary(appDir, execName string, binaries map[string]string) (string, string, error) {
	candidate := selectBinaryCandidate(execName, binaries)
	if candidate == "" {
		return "", "", fmt.Errorf("应用未声明适用于当前平台 (%s/%s) 的可执行文件", runtime.GOOS, runtime.GOARCH)
	}

	absDir, err := filepath.Abs(appDir)
	if err != nil {
		return "", "", fmt.Errorf("解析应用目录失败: %w", err)
	}

	cleanRel := filepath.Clean(filepath.FromSlash(candidate))
	if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return "", "", fmt.Errorf("非法可执行文件路径: %s", candidate)
	}

	absBin := filepath.Join(absDir, cleanRel)
	relCheck, err := filepath.Rel(absDir, absBin)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", "", fmt.Errorf("可执行文件路径越界: %s", candidate)
	}

	info, err := os.Stat(absBin)
	if err != nil && runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(absBin), ".exe") {
		if infoExe, errExe := os.Stat(absBin + ".exe"); errExe == nil {
			absBin += ".exe"
			cleanRel += ".exe"
			info = infoExe
			err = nil
		}
	}
	if err != nil {
		return "", "", fmt.Errorf("找不到可执行文件 %s: %w", cleanRel, err)
	}
	if info.IsDir() {
		return "", "", fmt.Errorf("可执行文件路径是目录而非文件: %s", cleanRel)
	}
	return absBin, filepath.ToSlash(cleanRel), nil
}

func normalizeRestartPolicy(policy string, background bool) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "always":
		return "always"
	case "on-failure":
		return "on-failure"
	case "no", "never":
		return "no"
	default:
		if background {
			return "always"
		}
		return "on-failure"
	}
}

func normalizeRestartSec(sec int) int {
	if sec <= 0 {
		return defaultRestartSec
	}
	return sec
}

func (m *ProcManager) getOrCreateProc(appID string) *managedProc {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.procs[appID]; ok {
		return p
	}
	p := &managedProc{
		appID: appID,
		state: ProcStopped,
	}
	m.procs[appID] = p
	return p
}

// Start launches the external binary for appID and starts daemon supervision.
func (m *ProcManager) Start(appID string) error {
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return fmt.Errorf("process manager is shutting down")
	}

	spec, err := loadAppLaunchSpec(appID)
	if err != nil {
		return err
	}

	p := m.getOrCreateProc(appID)
	p.mu.Lock()
	if p.state == ProcRunning || p.state == ProcStarting {
		p.mu.Unlock()
		return fmt.Errorf("服务 %s 已在运行中", appID)
	}
	// Cancel any pending backoff sleep if currently restarting.
	if p.stopCh != nil {
		select {
		case <-p.stopCh:
		default:
			close(p.stopCh)
		}
	}
	p.gen++
	gen := p.gen
	p.stopRequested = false
	p.stopCh = make(chan struct{})
	p.name = spec.name
	p.execPath = spec.relPath
	p.restartPolicy = spec.restartPolicy
	p.restartSec = spec.restartSec
	p.failStreak = 0
	p.nextRestartAt = 0
	p.lastError = ""
	p.lastStderr = ""
	p.state = ProcStarting
	p.mu.Unlock()

	if err := m.spawnOnce(p, gen, spec); err != nil {
		p.mu.Lock()
		if p.gen == gen {
			p.state = ProcFailed
			p.lastError = err.Error()
			p.pid = 0
		}
		p.mu.Unlock()
		UpdateAppStatus(appID, "error")
		return err
	}

	go m.superviseLoop(p, gen, spec)
	return nil
}

type appLaunchSpec struct {
	appID         string
	name          string
	appDir        string
	dataDir       string
	binPath       string
	relPath       string
	workingDir    string
	args          []string
	envMap        map[string]string
	restartPolicy string
	restartSec    int
	configSchema  []map[string]interface{}
	rawConfigJSON string
}

func loadAppLaunchSpec(appID string) (*appLaunchSpec, error) {
	if !ValidAppIDRegex.MatchString(appID) {
		return nil, fmt.Errorf("无效的应用 ID: %s", appID)
	}
	appDir := filepath.Join(GetWebAppsDir(), appID)
	diskM, err := loadDiskManifest(appID)
	if err != nil {
		return nil, fmt.Errorf("读取 manifest.json 失败: %w", err)
	}
	if !HasExecutable(diskM.Exec, diskM.Binaries) {
		return nil, fmt.Errorf("应用 %s 未声明可执行程序 (exec/binaries)", appID)
	}
	binPath, relPath, err := ResolveAppBinary(appDir, diskM.Exec, diskM.Binaries)
	if err != nil {
		return nil, err
	}

	name := diskM.Name
	if name == "" {
		name = appID
	}

	rawCfg := "{}"
	if dbApp, dbErr := GetAppStatus(appID); dbErr == nil && dbApp != nil {
		if strings.TrimSpace(dbApp.Config) != "" {
			rawCfg = dbApp.Config
		}
		if name == appID && dbApp.Manifest.Name != "" {
			name = dbApp.Manifest.Name
		}
	}

	dataDir := filepath.Join(appDir, "data")
	workDir := appDir
	if wd := strings.TrimSpace(diskM.WorkingDir); wd != "" && wd != "." {
		if wd == "data" || wd == "${WEBOS_DATA_DIR}" {
			workDir = dataDir
		} else {
			cleanWD := filepath.Clean(filepath.FromSlash(wd))
			if !filepath.IsAbs(cleanWD) && !strings.HasPrefix(cleanWD, "..") {
				workDir = filepath.Join(appDir, cleanWD)
			}
		}
	}

	return &appLaunchSpec{
		appID:         appID,
		name:          name,
		appDir:        appDir,
		dataDir:       dataDir,
		binPath:       binPath,
		relPath:       relPath,
		workingDir:    workDir,
		args:          diskM.Args,
		envMap:        diskM.Env,
		restartPolicy: normalizeRestartPolicy(diskM.RestartPolicy, diskM.Background),
		restartSec:    normalizeRestartSec(diskM.RestartSec),
		configSchema:  diskM.ConfigSchema,
		rawConfigJSON: rawCfg,
	}, nil
}

func (m *ProcManager) buildEnvAndConfigFile(spec *appLaunchSpec, httpPort int) ([]string, []string, error) {
	if err := os.MkdirAll(spec.dataDir, 0755); err != nil {
		return nil, nil, fmt.Errorf("创建数据目录失败: %w", err)
	}
	if err := os.MkdirAll(spec.workingDir, 0755); err != nil {
		return nil, nil, fmt.Errorf("创建工作目录失败: %w", err)
	}

	// Merge schema defaults with persisted user config.
	mergedCfg := make(map[string]interface{})
	for _, field := range spec.configSchema {
		if key, _ := field["key"].(string); key != "" {
			if def, ok := field["default"]; ok {
				mergedCfg[key] = def
			}
		}
	}
	var userCfg map[string]interface{}
	if json.Unmarshal([]byte(spec.rawConfigJSON), &userCfg) == nil {
		for k, v := range userCfg {
			mergedCfg[k] = v
		}
	}

	cfgFilePath := filepath.Join(spec.dataDir, "config.json")
	if cfgBytes, err := json.MarshalIndent(mergedCfg, "", "  "); err == nil {
		_ = os.WriteFile(cfgFilePath, cfgBytes, 0600)
	}

	port := config.Port()
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/api/ws", port)
	apiToken, _ := database.GetOrCreateAppAPIToken(spec.appID)
	appPortStr := ""
	if httpPort > 0 {
		appPortStr = strconv.Itoa(httpPort)
	}

	vars := map[string]string{
		"${WEBOS_APP_ID}":      spec.appID,
		"${WEBOS_APP_DIR}":     spec.appDir,
		"${WEBOS_DATA_DIR}":    spec.dataDir,
		"${WEBOS_CONFIG_FILE}": cfgFilePath,
		"${WEBOS_URL}":         baseURL,
		"${WEBOS_WS_URL}":      wsURL,
		"${WEBOS_API_TOKEN}":   apiToken,
		"${WEBOS_APP_PORT}":    appPortStr,
	}
	expandVars := func(s string) string {
		for k, v := range vars {
			s = strings.ReplaceAll(s, k, v)
		}
		return s
	}

	env := os.Environ()
	env = append(env,
		"WEBOS_APP_ID="+spec.appID,
		"WEBOS_APP_DIR="+spec.appDir,
		"WEBOS_DATA_DIR="+spec.dataDir,
		"WEBOS_CONFIG_FILE="+cfgFilePath,
		"WEBOS_URL="+baseURL,
		"WEBOS_WS_URL="+wsURL,
	)
	if appPortStr != "" {
		env = append(env, "WEBOS_APP_PORT="+appPortStr)
	}
	if apiToken != "" {
		env = append(env, "WEBOS_API_TOKEN="+apiToken)
	}
	for k, v := range mergedCfg {
		envKey := "WEBOS_CFG_" + sanitizeEnvKey(k)
		env = append(env, fmt.Sprintf("%s=%v", envKey, v))
	}
	for k, v := range spec.envMap {
		if strings.TrimSpace(k) != "" {
			env = append(env, k+"="+expandVars(v))
		}
	}

	args := make([]string, 0, len(spec.args))
	for _, a := range spec.args {
		args = append(args, expandVars(a))
	}
	return env, args, nil
}

func sanitizeEnvKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(k)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func allocateLoopbackPort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0
	}
	defer ln.Close()
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		return addr.Port
	}
	return 0
}

func (m *ProcManager) spawnOnce(p *managedProc, gen uint64, spec *appLaunchSpec) error {
	// Reload latest config from DB on each spawn/restart so config updates apply automatically.
	if dbApp, err := GetAppStatus(spec.appID); err == nil && dbApp != nil && strings.TrimSpace(dbApp.Config) != "" {
		spec.rawConfigJSON = dbApp.Config
	}

	if runtime.GOOS != "windows" {
		_ = os.Chmod(spec.binPath, 0755)
	}

	p.mu.Lock()
	if p.httpPort == 0 {
		p.httpPort = allocateLoopbackPort()
	}
	httpPort := p.httpPort
	p.mu.Unlock()

	env, args, err := m.buildEnvAndConfigFile(spec, httpPort)
	if err != nil {
		return err
	}

	cmd := exec.Command(spec.binPath, args...)
	cmd.Dir = spec.workingDir
	cmd.Env = env
	setProcAttrManaged(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("创建 stdout 管道失败: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("创建 stderr 管道失败: %w", err)
	}

	if err := cmd.Start(); err != nil {
		p.appendLog(spec.appDir, "system", fmt.Sprintf("启动失败: %v", err))
		return fmt.Errorf("启动进程失败: %w", err)
	}

	waitDone := make(chan error, 1)
	p.mu.Lock()
	if p.gen != gen || p.stopRequested {
		p.mu.Unlock()
		_ = killManagedProcess(cmd)
		_ = cmd.Wait()
		return fmt.Errorf("启动被中止")
	}
	p.cmd = cmd
	p.waitDone = waitDone
	p.pid = cmd.Process.Pid
	p.startedAt = time.Now().UnixMilli()
	p.stoppedAt = 0
	p.nextRestartAt = 0
	p.lastError = ""
	p.state = ProcRunning
	p.mu.Unlock()

	UpdateAppStatus(spec.appID, "running")
	p.appendLog(spec.appDir, "system", fmt.Sprintf("进程已启动 (PID=%d, exec=%s)", cmd.Process.Pid, spec.relPath))
	log.Printf("[Proc] started %s (pid=%d, exec=%s)", spec.appID, cmd.Process.Pid, spec.relPath)

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go func() {
		defer pipeWG.Done()
		m.readPipeLogs(p, spec.appDir, "stdout", stdoutPipe)
	}()
	go func() {
		defer pipeWG.Done()
		m.readPipeLogs(p, spec.appDir, "stderr", stderrPipe)
	}()

	go func() {
		pipeWG.Wait()
		waitDone <- cmd.Wait()
		close(waitDone)
	}()

	return nil
}

func (m *ProcManager) readPipeLogs(p *managedProc, appDir, stream string, r io.ReadCloser) {
	reader := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed != "" {
				p.appendLog(appDir, stream, trimmed)
				if stream == "stderr" {
					p.mu.Lock()
					p.lastStderr = trimmed
					p.mu.Unlock()
				}
			}
		}
		if err != nil {
			break
		}
	}
}

func (m *ProcManager) superviseLoop(p *managedProc, gen uint64, spec *appLaunchSpec) {
	for {
		p.mu.Lock()
		if p.gen != gen || p.stopRequested {
			p.mu.Unlock()
			return
		}
		waitDone := p.waitDone
		stopCh := p.stopCh
		startedAt := p.startedAt
		p.mu.Unlock()

		var waitErr error
		if waitDone != nil {
			waitErr = <-waitDone
		}

		exitCode := 0
		if waitErr != nil {
			if exitErr, ok := waitErr.(*exec.ExitError); ok {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = -1
			}
		}

		p.mu.Lock()
		if p.gen != gen || p.stopRequested {
			p.mu.Unlock()
			return
		}

		now := time.Now().UnixMilli()
		p.cmd = nil
		p.waitDone = nil
		p.pid = 0
		p.httpPort = 0
		p.stoppedAt = now
		p.lastExitCode = exitCode

		ranDuration := time.Duration(now-startedAt) * time.Millisecond
		if ranDuration >= healthyRunWindow {
			p.failStreak = 0
		}

		errSummary := ""
		if waitErr != nil {
			errSummary = fmt.Sprintf("exit code %d", exitCode)
			if p.lastStderr != "" {
				errSummary += ": " + p.lastStderr
			}
		}
		p.lastError = errSummary

		shouldRestart := p.restartPolicy == "always" || (p.restartPolicy == "on-failure" && exitCode != 0)
		if !shouldRestart {
			if exitCode != 0 {
				p.state = ProcFailed
				UpdateAppStatus(spec.appID, "error")
			} else {
				p.state = ProcStopped
				UpdateAppStatus(spec.appID, "stopped")
			}
			p.mu.Unlock()
			p.appendLog(spec.appDir, "system", fmt.Sprintf("进程已退出 (code=%d, policy=%s)", exitCode, p.restartPolicy))
			return
		}

		p.failStreak++
		shift := p.failStreak - 1
		if shift > 4 {
			shift = 4
		}
		delaySec := p.restartSec << shift
		if delaySec > maxBackoffSec {
			delaySec = maxBackoffSec
		}
		delay := time.Duration(delaySec) * time.Second
		p.restartCount++
		p.state = ProcRestarting
		p.nextRestartAt = time.Now().Add(delay).UnixMilli()
		p.mu.Unlock()

		UpdateAppStatus(spec.appID, "error")
		p.appendLog(spec.appDir, "system", fmt.Sprintf("进程异常退出 (code=%d)，%d 秒后自动守护重启 (第 %d 次)", exitCode, delaySec, p.restartCount))
		log.Printf("[Proc] %s exited (code=%d), restarting in %s (attempt=%d)", spec.appID, exitCode, delay, p.restartCount)

		timer := time.NewTimer(delay)
		select {
		case <-stopCh:
			timer.Stop()
			return
		case <-timer.C:
		}

		p.mu.Lock()
		if p.gen != gen || p.stopRequested {
			p.mu.Unlock()
			return
		}
		p.lastStderr = ""
		p.state = ProcStarting
		p.mu.Unlock()

		if err := m.spawnOnce(p, gen, spec); err != nil {
			p.mu.Lock()
			if p.gen == gen {
				p.state = ProcFailed
				p.lastError = err.Error()
			}
			p.mu.Unlock()
			UpdateAppStatus(spec.appID, "error")
			p.appendLog(spec.appDir, "system", fmt.Sprintf("守护重启失败: %v", err))
			return
		}
	}
}

// Stop gracefully terminates the managed binary for appID and disables auto-restart until started again.
func (m *ProcManager) Stop(appID string) error {
	m.mu.RLock()
	p, ok := m.procs[appID]
	m.mu.RUnlock()
	if !ok {
		UpdateAppStatus(appID, "stopped")
		return nil
	}

	p.mu.Lock()
	if p.state == ProcStopped && p.cmd == nil {
		p.mu.Unlock()
		UpdateAppStatus(appID, "stopped")
		return nil
	}
	p.gen++
	p.stopRequested = true
	if p.stopCh != nil {
		select {
		case <-p.stopCh:
		default:
			close(p.stopCh)
		}
	}
	cmd := p.cmd
	waitDone := p.waitDone
	if cmd != nil {
		p.state = ProcStopping
	} else {
		p.state = ProcStopped
		p.pid = 0
		p.nextRestartAt = 0
		p.stoppedAt = time.Now().UnixMilli()
	}
	p.mu.Unlock()

	if cmd != nil {
		appDir := filepath.Join(GetWebAppsDir(), appID)
		p.appendLog(appDir, "system", "正在停止进程 (SIGTERM)...")
		_ = terminateManagedProcess(cmd)

		if waitDone != nil {
			select {
			case <-waitDone:
			case <-time.After(stopGraceTimeout):
				p.appendLog(appDir, "system", "优雅退出超时，强制终止 (SIGKILL)")
				_ = killManagedProcess(cmd)
				select {
				case <-waitDone:
				case <-time.After(2 * time.Second):
				}
			}
		}

		p.mu.Lock()
		p.cmd = nil
		p.waitDone = nil
		p.pid = 0
		p.httpPort = 0
		p.nextRestartAt = 0
		p.stoppedAt = time.Now().UnixMilli()
		p.state = ProcStopped
		p.lastError = ""
		p.mu.Unlock()
		p.appendLog(appDir, "system", "进程已停止")
	}

	UpdateAppStatus(appID, "stopped")
	log.Printf("[Proc] stopped %s", appID)
	return nil
}

// Restart stops then starts the managed binary for appID.
func (m *ProcManager) Restart(appID string) error {
	if err := m.Stop(appID); err != nil {
		return err
	}
	return m.Start(appID)
}

// Remove stops the process (if running) and removes it from the managed process table.
func (m *ProcManager) Remove(appID string) {
	_ = m.Stop(appID)
	m.mu.Lock()
	delete(m.procs, appID)
	m.mu.Unlock()
}

// Enable sets autostart=true in DB (equivalent to `systemctl enable`).
func (m *ProcManager) Enable(appID string) error {
	return SetAppAutostart(appID, true)
}

// Disable sets autostart=false in DB (equivalent to `systemctl disable`).
func (m *ProcManager) Disable(appID string) error {
	return SetAppAutostart(appID, false)
}

// Status returns current systemd-style status for a single app.
func (m *ProcManager) Status(appID string) (*ProcInfo, error) {
	app, err := GetAppStatus(appID)
	diskM, diskErr := loadDiskManifest(appID)
	if err != nil && diskErr != nil {
		return nil, fmt.Errorf("应用 %s 不存在", appID)
	}

	m.mu.RLock()
	p := m.procs[appID]
	m.mu.RUnlock()

	if p != nil {
		info := p.snapshot()
		if app != nil {
			info.Autostart = app.Autostart
			if info.Name == "" {
				info.Name = app.Manifest.Name
			}
		}
		return &info, nil
	}

	if diskErr != nil || !HasExecutable(diskM.Exec, diskM.Binaries) {
		return nil, fmt.Errorf("应用 %s 不是外部程序服务", appID)
	}

	info := buildStoppedInfoFromManifest(appID, diskM, app)
	return &info, nil
}

// List returns status for all installed executable services (both running and stopped).
func (m *ProcManager) List() []ProcInfo {
	seen := make(map[string]ProcInfo)

	// Start from installed apps in DB so autostart flags & stopped units are included.
	if apps, err := ListInstalledApps(); err == nil {
		for _, app := range apps {
			diskM, err := loadDiskManifest(app.ID)
			if err != nil {
				continue
			}
			if !HasExecutable(diskM.Exec, diskM.Binaries) {
				continue
			}
			a := app
			seen[app.ID] = buildStoppedInfoFromManifest(app.ID, diskM, &a)
		}
	}

	// Overlay live runtime state from managed processes.
	m.mu.RLock()
	procsCopy := make([]*managedProc, 0, len(m.procs))
	for _, p := range m.procs {
		procsCopy = append(procsCopy, p)
	}
	m.mu.RUnlock()

	for _, p := range procsCopy {
		info := p.snapshot()
		if existing, ok := seen[p.appID]; ok {
			info.Autostart = existing.Autostart
			if info.Name == "" {
				info.Name = existing.Name
			}
			if info.ExecPath == "" {
				info.ExecPath = existing.ExecPath
			}
		} else if app, err := GetAppStatus(p.appID); err == nil {
			info.Autostart = app.Autostart
		}
		seen[p.appID] = info
	}

	out := make([]ProcInfo, 0, len(seen))
	for _, info := range seen {
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].AppID < out[j].AppID
	})
	return out
}

func buildStoppedInfoFromManifest(appID string, m *WebAppManifest, app *InstalledApp) ProcInfo {
	name := m.Name
	if name == "" {
		name = appID
	}
	execRel := selectBinaryCandidate(m.Exec, m.Binaries)
	autostart := m.Background
	if app != nil {
		autostart = app.Autostart
		if app.Manifest.Name != "" {
			name = app.Manifest.Name
		}
	}
	return ProcInfo{
		AppID:         appID,
		Name:          name,
		State:         ProcStopped,
		ActiveState:   "inactive",
		SubState:      "dead",
		RestartPolicy: normalizeRestartPolicy(m.RestartPolicy, m.Background),
		RestartSec:    normalizeRestartSec(m.RestartSec),
		Autostart:     autostart,
		ExecPath:      execRel,
	}
}

func (p *managedProc) snapshot() ProcInfo {
	p.mu.Lock()
	defer p.mu.Unlock()

	activeState, subState := mapSystemdStates(p.state)
	var uptimeSec int64
	var memBytes int64
	if p.state == ProcRunning && p.startedAt > 0 {
		uptimeSec = (time.Now().UnixMilli() - p.startedAt) / 1000
		if uptimeSec < 0 {
			uptimeSec = 0
		}
		memBytes = readProcessRSSBytes(p.pid)
	}

	return ProcInfo{
		AppID:         p.appID,
		Name:          p.name,
		State:         p.state,
		ActiveState:   activeState,
		SubState:      subState,
		PID:           p.pid,
		Memory:        memBytes,
		UptimeSec:     uptimeSec,
		StartedAt:     p.startedAt,
		StoppedAt:     p.stoppedAt,
		NextRestartAt: p.nextRestartAt,
		RestartCount:  p.restartCount,
		RestartPolicy: p.restartPolicy,
		RestartSec:    p.restartSec,
		LastExitCode:  p.lastExitCode,
		Error:         p.lastError,
		ExecPath:      p.execPath,
		HTTPPort:      p.httpPort,
	}
}

// GetAppHTTPPort returns the loopback HTTP port assigned to a running managed binary.
func (m *ProcManager) GetAppHTTPPort(appID string) (int, bool) {
	m.mu.RLock()
	p := m.procs[appID]
	m.mu.RUnlock()
	if p == nil {
		return 0, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.httpPort <= 0 || (p.state != ProcRunning && p.state != ProcStarting) {
		return 0, false
	}
	return p.httpPort, true
}

func mapSystemdStates(state ProcState) (string, string) {
	switch state {
	case ProcRunning:
		return "active", "running"
	case ProcStarting:
		return "activating", "start"
	case ProcRestarting:
		return "activating", "auto-restart"
	case ProcStopping:
		return "deactivating", "stop-sigterm"
	case ProcFailed:
		return "failed", "failed"
	default:
		return "inactive", "dead"
	}
}

func (p *managedProc) appendLog(appDir, stream, msg string) {
	entry := ProcLogLine{
		Timestamp: time.Now().UnixMilli(),
		Stream:    stream,
		Message:   msg,
	}

	p.logMu.Lock()
	p.logs = append(p.logs, entry)
	if len(p.logs) > maxProcLogLines {
		p.logs = append([]ProcLogLine(nil), p.logs[len(p.logs)-maxProcLogLines:]...)
	}

	logDir := filepath.Join(appDir, "logs")
	if err := os.MkdirAll(logDir, 0755); err == nil {
		logPath := filepath.Join(logDir, "service.log")
		if info, err := os.Stat(logPath); err == nil && info.Size() >= maxProcLogBytes {
			_ = os.Rename(logPath, logPath+".1")
		}
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			line := fmt.Sprintf("%s [%s] %s\n", time.UnixMilli(entry.Timestamp).Format("2006-01-02 15:04:05"), stream, msg)
			_, _ = f.WriteString(line)
			_ = f.Close()
		}
	}
	p.logMu.Unlock()
}

// GetLogs returns recent log lines for appID and the on-disk log file path.
func (m *ProcManager) GetLogs(appID string, limit int) ([]ProcLogLine, string, error) {
	if !ValidAppIDRegex.MatchString(appID) {
		return nil, "", fmt.Errorf("无效的应用 ID: %s", appID)
	}
	if limit <= 0 || limit > maxProcLogLines {
		limit = 200
	}

	logPath := filepath.Join(GetWebAppsDir(), appID, "logs", "service.log")

	m.mu.RLock()
	p := m.procs[appID]
	m.mu.RUnlock()

	if p != nil {
		p.logMu.Lock()
		if len(p.logs) > 0 {
			start := 0
			if len(p.logs) > limit {
				start = len(p.logs) - limit
			}
			res := append([]ProcLogLine(nil), p.logs[start:]...)
			p.logMu.Unlock()
			return res, logPath, nil
		}
		p.logMu.Unlock()
	}

	// Fallback: read tail from service.log on disk (e.g. after server restart).
	lines, err := readDiskLogTail(logPath, limit)
	if err != nil {
		if os.IsNotExist(err) {
			return []ProcLogLine{}, logPath, nil
		}
		return nil, logPath, err
	}
	return lines, logPath, nil
}

func readDiskLogTail(logPath string, limit int) ([]ProcLogLine, error) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil, err
	}
	rawLines := strings.Split(strings.TrimRight(string(data), "\r\n"), "\n")
	if len(rawLines) == 1 && rawLines[0] == "" {
		return []ProcLogLine{}, nil
	}
	if len(rawLines) > limit {
		rawLines = rawLines[len(rawLines)-limit:]
	}
	out := make([]ProcLogLine, 0, len(rawLines))
	for _, raw := range rawLines {
		out = append(out, parseLogFileLine(raw))
	}
	return out, nil
}

func parseLogFileLine(raw string) ProcLogLine {
	// Format: "2006-01-02 15:04:05 [stream] message"
	if len(raw) > 22 && raw[19] == ' ' && raw[20] == '[' {
		if ts, err := time.ParseInLocation("2006-01-02 15:04:05", raw[:19], time.Local); err == nil {
			if closeIdx := strings.IndexByte(raw[21:], ']'); closeIdx > 0 {
				stream := raw[21 : 21+closeIdx]
				msg := strings.TrimPrefix(raw[21+closeIdx+1:], " ")
				return ProcLogLine{
					Timestamp: ts.UnixMilli(),
					Stream:    stream,
					Message:   msg,
				}
			}
		}
	}
	return ProcLogLine{Stream: "stdout", Message: raw}
}

// ClearLogs clears both in-memory and on-disk logs for appID.
func (m *ProcManager) ClearLogs(appID string) error {
	if !ValidAppIDRegex.MatchString(appID) {
		return fmt.Errorf("无效的应用 ID: %s", appID)
	}
	m.mu.RLock()
	p := m.procs[appID]
	m.mu.RUnlock()

	logPath := filepath.Join(GetWebAppsDir(), appID, "logs", "service.log")
	if p != nil {
		p.logMu.Lock()
		p.logs = nil
		_ = os.Remove(logPath)
		_ = os.Remove(logPath + ".1")
		p.logMu.Unlock()
		return nil
	}
	_ = os.Remove(logPath)
	_ = os.Remove(logPath + ".1")
	return nil
}

// StartAutostartApps launches all installed executable services with autostart enabled.
func (m *ProcManager) StartAutostartApps() {
	apps, err := ListInstalledApps()
	if err != nil {
		return
	}
	for _, app := range apps {
		if !app.Autostart {
			continue
		}
		diskM, err := loadDiskManifest(app.ID)
		if err != nil || !HasExecutable(diskM.Exec, diskM.Binaries) {
			continue
		}
		if err := m.Start(app.ID); err != nil {
			log.Printf("[Proc] failed to autostart %s: %v", app.ID, err)
		}
	}
}

// Close stops all supervised processes cleanly during server shutdown.
func (m *ProcManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(appID string) {
			defer wg.Done()
			_ = m.Stop(appID)
		}(id)
	}
	wg.Wait()
}

// ParseRestartSec helper used in tests or CLI formatting if needed.
func formatPID(pid int) string {
	if pid <= 0 {
		return "-"
	}
	return strconv.Itoa(pid)
}
