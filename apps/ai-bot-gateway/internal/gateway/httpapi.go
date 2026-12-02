package gateway

import (
	"encoding/json"
	"net/http"
	"strings"

	"ai-bot-gateway/internal/webos"
)

// NewHTTPHandler builds the local HTTP control API consumed by the WebOS UI (via /api/apps/:appId/proxy/*).
func NewHTTPHandler(mgr *Manager, client *webos.Client) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"webosConnected": client.IsConnected(),
			"webosError":     client.LastError(),
			"channels":       mgr.StatusList(),
		})
	})

	mux.HandleFunc("/api/channels/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/channels/")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) < 2 || parts[0] == "" {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}
		channelID := parts[0]
		action := parts[1]

		switch action {
		case "config":
			if r.Method != http.MethodPut && r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var cfg ChannelConfig
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
				return
			}
			if err := mgr.UpdateChannelConfig(channelID, cfg); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})

		case "start":
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if err := mgr.StartChannel(channelID); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})

		case "stop":
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if err := mgr.StopChannel(channelID); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})

		case "restart":
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if err := mgr.RestartChannel(channelID); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})

		case "logs":
			switch r.Method {
			case http.MethodGet:
				writeJSON(w, http.StatusOK, map[string]interface{}{
					"logs": mgr.GetChannelLogs(channelID),
				})
			case http.MethodDelete:
				mgr.ClearChannelLogs(channelID)
				writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			}

		case "action":
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var req struct {
				Action  string          `json:"action"`
				Payload json.RawMessage `json:"payload"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
				writeJSONError(w, http.StatusBadRequest, "action is required")
				return
			}
			res, err := mgr.HandleChannelAction(r.Context(), channelID, req.Action, req.Payload)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "data": res})

		default:
			writeJSONError(w, http.StatusNotFound, "unknown channel endpoint")
		}
	})

	return mux
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]interface{}{"error": msg})
}
