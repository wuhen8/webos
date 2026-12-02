package handler

import (
	"encoding/json"

	"webos-backend/internal/service"
)

func init() {
	RegisterHandlers(map[string]Handler{
		"proc.list":       handleProcList,
		"proc.status":     handleProcStatus,
		"proc.start":      handleProcStart,
		"proc.stop":       handleProcStop,
		"proc.restart":    handleProcRestart,
		"proc.enable":     handleProcEnable,
		"proc.disable":    handleProcDisable,
		"proc.logs":       handleProcLogs,
		"proc.clear_logs": handleProcClearLogs,
	})
}

func handleProcList(c *WSConn, raw json.RawMessage) {
	var p struct{ baseReq }
	_ = json.Unmarshal(raw, &p)
	go func() {
		c.Reply("proc.list", p.ReqID, service.GetProcManager().List())
	}()
}

func handleProcStatus(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.status", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		info, err := service.GetProcManager().Status(p.AppID)
		c.ReplyResult("proc.status", p.ReqID, info, err)
	}()
}

func handleProcStart(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.start", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		c.ReplyResult("proc.start", p.ReqID, nil, service.GetProcManager().Start(p.AppID))
	}()
}

func handleProcStop(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.stop", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		c.ReplyResult("proc.stop", p.ReqID, nil, service.GetProcManager().Stop(p.AppID))
	}()
}

func handleProcRestart(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.restart", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		c.ReplyResult("proc.restart", p.ReqID, nil, service.GetProcManager().Restart(p.AppID))
	}()
}

func handleProcEnable(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.enable", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		c.ReplyResult("proc.enable", p.ReqID, nil, service.GetProcManager().Enable(p.AppID))
	}()
}

func handleProcDisable(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.disable", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		c.ReplyResult("proc.disable", p.ReqID, nil, service.GetProcManager().Disable(p.AppID))
	}()
}

func handleProcLogs(c *WSConn, raw json.RawMessage) {
	var p struct {
		appReq
		Lines int `json:"lines"`
	}
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.logs", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		lines, logPath, err := service.GetProcManager().GetLogs(p.AppID, p.Lines)
		if err != nil {
			c.ReplyErr("proc.logs", p.ReqID, err)
			return
		}
		c.Reply("proc.logs", p.ReqID, map[string]interface{}{
			"appId":   p.AppID,
			"lines":   lines,
			"logPath": logPath,
		})
	}()
}

func handleProcClearLogs(c *WSConn, raw json.RawMessage) {
	var p appReq
	_ = json.Unmarshal(raw, &p)
	if p.AppID == "" {
		c.ReplyErr("proc.clear_logs", p.ReqID, errRequired("appId"))
		return
	}
	go func() {
		c.ReplyResult("proc.clear_logs", p.ReqID, nil, service.GetProcManager().ClearLogs(p.AppID))
	}()
}
