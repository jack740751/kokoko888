// Package config loads and validates the xbnode local configuration file.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Config is the xbnode local configuration (JSON file).
type Config struct {
	// PanelURL is the base URL of the Xboard panel, e.g. https://example.com
	PanelURL string `json:"panel_url"`
	// Token is the Xboard server_token used for UniProxy authentication.
	// It must never be logged.
	Token string `json:"token"`
	// NodeID is the node code (v2_server.code) as string, e.g. "15721".
	NodeID string `json:"node_id"`
	// NodeType is the node protocol type, phase 1 only supports "anytls".
	NodeType string `json:"node_type"`
	// DataDir stores certs and pending traffic state.
	DataDir string `json:"data_dir"`
	// ListenPortOverride, when > 0, overrides the panel server_port.
	ListenPortOverride int `json:"listen_port_override"`
	// LogLevel: debug, info, warn, error.
	LogLevel string `json:"log_level"`
	// V2RayAPIListen is the local gRPC stats listen address.
	V2RayAPIListen string `json:"v2ray_api_listen"`
	// ClashAPIListen is the local clash API listen address.
	ClashAPIListen string `json:"clash_api_listen"`
	// ClashAPISecret is the clash API secret (optional).
	ClashAPISecret string `json:"clash_api_secret"`
	// AliveTracking enables per-connection tracking for online-IP
	// reporting (clash API traffic manager). Default off: it adds
	// per-connection overhead and phase 1 does not enforce device
	// limits. Traffic byte accounting is unaffected.
	AliveTracking bool `json:"alive_tracking"`
}

// Load reads and validates the config file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.NodeType == "" {
		c.NodeType = "anytls"
	}
	if c.DataDir == "" {
		c.DataDir = "/etc/xbnode/data"
	}
	if c.LogLevel == "" {
		c.LogLevel = "warn"
	}
	if c.V2RayAPIListen == "" {
		c.V2RayAPIListen = "127.0.0.1:10085"
	}
	if c.ClashAPIListen == "" {
		c.ClashAPIListen = "127.0.0.1:9090"
	}
	c.PanelURL = strings.TrimRight(c.PanelURL, "/")
}

// Validate checks required fields.
func (c *Config) Validate() error {
	if c.PanelURL == "" {
		return errors.New("panel_url is required")
	}
	if c.Token == "" {
		return errors.New("token is required")
	}
	if c.NodeID == "" {
		return errors.New("node_id is required")
	}
	if c.NodeType != "anytls" {
		return fmt.Errorf("unsupported node_type %q (phase 1 only supports anytls)", c.NodeType)
	}
	if c.ListenPortOverride < 0 || c.ListenPortOverride > 65535 {
		return fmt.Errorf("invalid listen_port_override %d", c.ListenPortOverride)
	}
	return nil
}
