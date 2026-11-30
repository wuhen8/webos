package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"webos-backend/internal/service"

	"gopkg.in/yaml.v3"
)

func init() {
	RegisterHandlers(map[string]Handler{
		"docker.check":               handleDockerCheck,
		"docker.compose_ps":          handleDockerComposePs,
		"docker.container_logs":      handleDockerContainerLogs,
		"docker.compose_logs":        handleDockerComposeLogs,
		"docker.compose_create":      handleDockerComposeCreate,
		"docker.pull":                handleDockerPull,
		"docker.logs_subscribe":      handleDockerLogsSubscribe,
		"docker.logs_unsubscribe":    handleDockerLogsUnsubscribe,
		"docker.network_inspect":     handleDockerNetworkInspect,
		"docker.network_create":      handleDockerNetworkCreate,
		"docker.network_remove":      handleDockerNetworkRemove,
		"docker.volume_inspect":      handleDockerVolumeInspect,
		"docker.volume_create":       handleDockerVolumeCreate,
		"docker.volume_remove":       handleDockerVolumeRemove,
	})
}

func handleDockerComposePs(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		ConfigFile string `json:"configFile"`
	}
	json.Unmarshal(raw, &p)
	if p.ConfigFile == "" {
		c.ReplyErr("docker.compose_ps", p.ReqID, errRequired("configFile"))
		return
	}
	go func() {
		containers, err := dockerSvc.GetComposeContainers(p.ConfigFile)
		c.ReplyResult("docker.compose_ps", p.ReqID, containers, err)
	}()
}

func handleDockerContainerLogs(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Data string `json:"data"`
		Tail string `json:"tail"`
	}
	json.Unmarshal(raw, &p)
	if p.Data == "" {
		c.ReplyErr("docker.container_logs", p.ReqID, errRequired("container id"))
		return
	}
	tail := p.Tail
	if tail == "" {
		tail = "200"
	}
	go func() {
		logs, err := dockerSvc.GetContainerLogs(p.Data, tail)
		if err != nil {
			c.ReplyErr("docker.container_logs", p.ReqID, err)
		} else {
			c.Reply("docker.container_logs", p.ReqID, map[string]string{"logs": logs})
		}
	}()
}

func handleDockerComposeLogs(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		ProjectDir string `json:"projectDir"`
		Tail       string `json:"tail"`
	}
	json.Unmarshal(raw, &p)
	if p.ProjectDir == "" {
		c.ReplyErr("docker.compose_logs", p.ReqID, errRequired("projectDir"))
		return
	}
	tail := p.Tail
	if tail == "" {
		tail = "100"
	}
	go func() {
		logs, err := dockerSvc.GetComposeLogs(p.ProjectDir, tail)
		if err != nil {
			c.ReplyErr("docker.compose_logs", p.ReqID, err)
		} else {
			c.Reply("docker.compose_logs", p.ReqID, map[string]string{"logs": logs})
		}
	}()
}

func handleDockerComposeCreate(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		ProjectDir  string `json:"projectDir"`
		YamlContent string `json:"yamlContent"`
		AutoUp      bool   `json:"autoUp"`
	}
	json.Unmarshal(raw, &p)
	if p.ProjectDir == "" || p.YamlContent == "" {
		c.ReplyErr("docker.compose_create", p.ReqID, errRequired("projectDir 和 yamlContent"))
		return
	}
	if !filepath.IsAbs(p.ProjectDir) {
		c.ReplyErr("docker.compose_create", p.ReqID, fmt.Errorf("projectDir 必须是绝对路径"))
		return
	}
	go func() {
		var yamlCheck interface{}
		if err := yaml.Unmarshal([]byte(p.YamlContent), &yamlCheck); err != nil {
			c.ReplyErr("docker.compose_create", p.ReqID, fmt.Errorf("YAML 格式无效: %s", err.Error()))
			return
		}
		if err := os.MkdirAll(p.ProjectDir, 0755); err != nil {
			c.ReplyErr("docker.compose_create", p.ReqID, fmt.Errorf("创建目录失败: %s", err.Error()))
			return
		}
		composePath := filepath.Join(p.ProjectDir, "docker-compose.yml")
		if err := os.WriteFile(composePath, []byte(p.YamlContent), 0644); err != nil {
			c.ReplyErr("docker.compose_create", p.ReqID, fmt.Errorf("写入文件失败: %s", err.Error()))
			return
		}
		if p.AutoUp {
			projectDir := p.ProjectDir
			service.GetTaskManager().Submit("docker.compose_up", "启动 "+filepath.Base(projectDir), func(ctx context.Context, r *service.ProgressReporter) (string, error) {
				r.AppendLog("启动 Docker Compose 项目: " + projectDir)
				if err := dockerSvc.ComposeActionWithLog(ctx, projectDir, "up", func(line string) {
					r.AppendLog(line)
				}); err != nil {
					r.AppendLog(fmt.Sprintf("启动失败: %v", err))
					return "", err
				}
				r.AppendLog("启动完成")
				return "启动成功", nil
			}, service.WithOutputMode(service.TaskOutputLog))
		}
		c.Reply("docker.compose_create", p.ReqID, map[string]string{"composePath": composePath})
	}()
}

func handleDockerPull(c *WSConn, raw json.RawMessage) {
	var p struct {
		Name string `json:"name"`
	}
	json.Unmarshal(raw, &p)
	if p.Name != "" {
		imageName := p.Name
		service.GetTaskManager().Submit("docker.pull", "拉取 "+imageName, func(ctx context.Context, r *service.ProgressReporter) (string, error) {
			if err := dockerSvc.PullImage(ctx, imageName, func(progress float64, message string) {
				r.Report(progress, 0, 0, 0, 0, message)
			}); err != nil {
				return "", err
			}
			return "镜像 " + imageName + " 拉取成功", nil
		})
	}
}

func handleDockerLogsSubscribe(c *WSConn, raw json.RawMessage) {
	var p struct {
		Data string `json:"data"`
		Tail string `json:"tail"`
	}
	json.Unmarshal(raw, &p)

	containerID := p.Data
	if containerID == "" {
		return
	}

	c.LogSubMu.Lock()
	if c.LogSubDone != nil {
		close(c.LogSubDone)
	}
	subDone := make(chan struct{})
	c.LogSubDone = subDone
	c.LogSubMu.Unlock()

	tail := p.Tail
	if tail == "" {
		tail = "200"
	}

	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// Cancel streaming when unsubscribe or connection close
		go func() {
			select {
			case <-subDone:
				cancel()
			case <-c.Done:
				cancel()
			}
		}()

		err := dockerSvc.StreamContainerLogs(ctx, containerID, tail, func(chunk string) {
			c.Notify("docker.logs", map[string]string{"containerId": containerID, "logs": chunk})
		})
		if err != nil && ctx.Err() == nil {
			c.Notify("docker.logs", map[string]string{"containerId": containerID, "logs": "获取日志失败: " + err.Error()})
		}
	}()
}

func handleDockerLogsUnsubscribe(c *WSConn, raw json.RawMessage) {
	c.LogSubMu.Lock()
	if c.LogSubDone != nil {
		close(c.LogSubDone)
		c.LogSubDone = nil
	}
	c.LogSubMu.Unlock()
}

// --- Network handlers ---

func handleDockerNetworkInspect(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Data string `json:"data"`
	}
	json.Unmarshal(raw, &p)
	if p.Data == "" {
		c.ReplyErr("docker.network_inspect", p.ReqID, errRequired("network id"))
		return
	}
	go func() {
		data, err := dockerSvc.InspectNetwork(p.Data)
		c.ReplyResult("docker.network_inspect", p.ReqID, data, err)
	}()
}

func handleDockerNetworkCreate(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Name   string `json:"name"`
		Driver string `json:"driver"`
	}
	json.Unmarshal(raw, &p)
	if p.Name == "" {
		c.ReplyErr("docker.network_create", p.ReqID, errRequired("name"))
		return
	}
	go func() {
		err := dockerSvc.CreateNetwork(p.Name, p.Driver)
		if err != nil {
			c.ReplyErr("docker.network_create", p.ReqID, err)
		} else {
			c.Reply("docker.network_create", p.ReqID, map[string]string{"status": "ok"})
		}
	}()
}

func handleDockerNetworkRemove(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Data string `json:"data"`
	}
	json.Unmarshal(raw, &p)
	if p.Data == "" {
		c.ReplyErr("docker.network_remove", p.ReqID, errRequired("network id"))
		return
	}
	go func() {
		err := dockerSvc.RemoveNetwork(p.Data)
		if err != nil {
			c.ReplyErr("docker.network_remove", p.ReqID, err)
		} else {
			c.Reply("docker.network_remove", p.ReqID, map[string]string{"status": "ok"})
		}
	}()
}

// --- Volume handlers ---

func handleDockerVolumeInspect(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Data string `json:"data"`
	}
	json.Unmarshal(raw, &p)
	if p.Data == "" {
		c.ReplyErr("docker.volume_inspect", p.ReqID, errRequired("volume name"))
		return
	}
	go func() {
		data, err := dockerSvc.InspectVolume(p.Data)
		c.ReplyResult("docker.volume_inspect", p.ReqID, data, err)
	}()
}

func handleDockerVolumeCreate(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Name   string `json:"name"`
		Driver string `json:"driver"`
	}
	json.Unmarshal(raw, &p)
	if p.Name == "" {
		c.ReplyErr("docker.volume_create", p.ReqID, errRequired("name"))
		return
	}
	go func() {
		err := dockerSvc.CreateVolume(p.Name, p.Driver)
		if err != nil {
			c.ReplyErr("docker.volume_create", p.ReqID, err)
		} else {
			c.Reply("docker.volume_create", p.ReqID, map[string]string{"status": "ok"})
		}
	}()
}

func handleDockerVolumeRemove(c *WSConn, raw json.RawMessage) {
	var p struct {
		baseReq
		Data  string `json:"data"`
		Force bool   `json:"force"`
	}
	json.Unmarshal(raw, &p)
	if p.Data == "" {
		c.ReplyErr("docker.volume_remove", p.ReqID, errRequired("volume name"))
		return
	}
	go func() {
		err := dockerSvc.RemoveVolume(p.Data, p.Force)
		if err != nil {
			c.ReplyErr("docker.volume_remove", p.ReqID, err)
		} else {
			c.Reply("docker.volume_remove", p.ReqID, map[string]string{"status": "ok"})
		}
	}()
}

func handleDockerCheck(c *WSConn, raw json.RawMessage) {
	var p baseReq
	json.Unmarshal(raw, &p)
	go func() {
		available := dockerSvc.CheckAvailableNow()
		c.ReplyResult("docker.check", p.ReqID, map[string]bool{"available": available}, nil)
	}()
}
