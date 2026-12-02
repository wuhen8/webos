package gateway

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	ProxyModeDirect = "direct"
	ProxyModeCustom = "custom"
	ProxyModeSystem = "system"
)

// ChannelConfig stores persistent configuration for one messaging platform adapter.
type ChannelConfig struct {
	ID         string            `json:"id"`
	Enabled    bool              `json:"enabled"`
	ProxyMode  string            `json:"proxyMode,omitempty"` // direct | custom | system
	Proxy      string            `json:"proxy,omitempty"`
	AllowedIDs []string          `json:"allowedIds,omitempty"`
	Settings   map[string]string `json:"settings"`
}

// GatewayConfig stores all channel configs in $WEBOS_DATA_DIR/gateway.json.
type GatewayConfig struct {
	Channels map[string]ChannelConfig `json:"channels"`
}

func defaultGatewayConfig() GatewayConfig {
	return GatewayConfig{
		Channels: map[string]ChannelConfig{
			"telegram": {
				ID:       "telegram",
				Enabled:  false,
				Settings: map[string]string{"bot_token": ""},
			},
			"feishu": {
				ID:       "feishu",
				Enabled:  false,
				Settings: map[string]string{"app_id": "", "app_secret": ""},
			},
			"qq": {
				ID:       "qq",
				Enabled:  false,
				Settings: map[string]string{"app_id": "", "app_secret": ""},
			},
			"weixin": {
				ID:       "weixin",
				Enabled:  false,
				Settings: map[string]string{
					"base_url":       "https://ilinkai.weixin.qq.com",
					"login_base_url": "https://ilinkai.weixin.qq.com",
					"cdn_base_url":   "https://novac2c.cdn.weixin.qq.com/c2c",
					"bot_token":      "",
					"bot_type":       "3",
					"route_tag":      "",
				},
			},
		},
	}
}

func loadGatewayConfig(dataDir string) GatewayConfig {
	cfg := defaultGatewayConfig()
	path := filepath.Join(dataDir, "gateway.json")
	if raw, err := os.ReadFile(path); err == nil {
		var loaded GatewayConfig
		if json.Unmarshal(raw, &loaded) == nil && loaded.Channels != nil {
			for id, ch := range loaded.Channels {
				if ch.Settings == nil {
					ch.Settings = make(map[string]string)
				}
				ch.ID = id
				// Merge onto defaults so newly added fields exist
				if def, ok := cfg.Channels[id]; ok {
					for k, v := range def.Settings {
						if _, exists := ch.Settings[k]; !exists {
							ch.Settings[k] = v
						}
					}
				}
				cfg.Channels[id] = ch
			}
		}
	}

	// Bootstrap optional settings from WEBOS_CFG_* env vars if gateway.json didn't set them.
	applyEnvBootstrap(&cfg)
	for id, ch := range cfg.Channels {
		if ch.ProxyMode == "" {
			if strings.TrimSpace(ch.Proxy) != "" {
				ch.ProxyMode = ProxyModeCustom
			} else {
				ch.ProxyMode = ProxyModeDirect
			}
		}
		cfg.Channels[id] = ch
	}
	return cfg
}

func applyEnvBootstrap(cfg *GatewayConfig) {
	// Per-channel optional proxy bootstrap (never broadcast one global proxy to all channels).
	envProxyMap := map[string]string{
		"telegram": "WEBOS_CFG_TELEGRAM_PROXY",
		"feishu":   "WEBOS_CFG_FEISHU_PROXY",
		"qq":       "WEBOS_CFG_QQ_PROXY",
		"weixin":   "WEBOS_CFG_WEIXIN_PROXY",
	}
	for id, envKey := range envProxyMap {
		if p := strings.TrimSpace(os.Getenv(envKey)); p != "" {
			if ch, ok := cfg.Channels[id]; ok && ch.Proxy == "" && ch.ProxyMode == "" {
				ch.ProxyMode = ProxyModeCustom
				ch.Proxy = p
				cfg.Channels[id] = ch
			}
		}
	}
	if tok := strings.TrimSpace(os.Getenv("WEBOS_CFG_TELEGRAM_TOKEN")); tok != "" {
		ch := cfg.Channels["telegram"]
		if ch.Settings["bot_token"] == "" {
			ch.Settings["bot_token"] = tok
			ch.Enabled = true
			cfg.Channels["telegram"] = ch
		}
	}
	if appID := strings.TrimSpace(os.Getenv("WEBOS_CFG_FEISHU_APP_ID")); appID != "" {
		ch := cfg.Channels["feishu"]
		if ch.Settings["app_id"] == "" {
			ch.Settings["app_id"] = appID
			ch.Settings["app_secret"] = strings.TrimSpace(os.Getenv("WEBOS_CFG_FEISHU_APP_SECRET"))
			if ch.Settings["app_secret"] != "" {
				ch.Enabled = true
			}
			cfg.Channels["feishu"] = ch
		}
	}
	if appID := strings.TrimSpace(os.Getenv("WEBOS_CFG_QQ_APP_ID")); appID != "" {
		ch := cfg.Channels["qq"]
		if ch.Settings["app_id"] == "" {
			ch.Settings["app_id"] = appID
			ch.Settings["app_secret"] = strings.TrimSpace(os.Getenv("WEBOS_CFG_QQ_APP_SECRET"))
			if ch.Settings["app_secret"] != "" {
				ch.Enabled = true
			}
			cfg.Channels["qq"] = ch
		}
	}
}

func saveGatewayConfig(dataDir string, cfg GatewayConfig) error {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dataDir, "gateway.json")
	tmp := path + ".tmp"
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ResolveChannelProxy resolves effective proxy mode and optional parsed URL for one channel.
func ResolveChannelProxy(cfg ChannelConfig) (string, *url.URL, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.ProxyMode))
	proxyStr := strings.TrimSpace(cfg.Proxy)
	if mode == "" {
		if proxyStr != "" {
			mode = ProxyModeCustom
		} else {
			mode = ProxyModeDirect
		}
	}

	switch mode {
	case ProxyModeDirect, ProxyModeSystem:
		return mode, nil, nil
	case ProxyModeCustom:
		if proxyStr == "" {
			return mode, nil, fmt.Errorf("已选择自定义代理，请填写代理地址（例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080）")
		}
		u, err := url.Parse(proxyStr)
		if err != nil {
			return mode, nil, fmt.Errorf("代理地址格式无效: %w", err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" && scheme != "socks5" && scheme != "socks5h" {
			return mode, nil, fmt.Errorf("不支持的代理协议 %q，仅支持 http / https / socks5 / socks5h", u.Scheme)
		}
		if u.Host == "" {
			return mode, nil, fmt.Errorf("代理地址缺少主机与端口，例如 http://127.0.0.1:7890")
		}
		return mode, u, nil
	default:
		return mode, nil, fmt.Errorf("无效的代理模式 %q", cfg.ProxyMode)
	}
}

// NormalizeAndValidateProxy validates and normalizes a channel's ProxyMode and Proxy fields before saving.
func NormalizeAndValidateProxy(cfg *ChannelConfig) error {
	mode, _, err := ResolveChannelProxy(*cfg)
	if err != nil {
		return err
	}
	cfg.ProxyMode = mode
	cfg.Proxy = strings.TrimSpace(cfg.Proxy)
	return nil
}

// ProxyDescription returns a human-readable summary of a channel's effective network mode.
func ProxyDescription(cfg ChannelConfig) string {
	mode, u, err := ResolveChannelProxy(cfg)
	if err != nil {
		return "代理配置无效: " + err.Error()
	}
	switch mode {
	case ProxyModeCustom:
		return "自定义代理 (" + u.Redacted() + ")"
	case ProxyModeSystem:
		return "跟随系统环境变量代理"
	default:
		return "直连 (不使用代理)"
	}
}
