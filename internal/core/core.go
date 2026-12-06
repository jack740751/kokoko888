// Package core manages the embedded sing-box instance: building its JSON
// config from panel data, starting/stopping it, reading per-user traffic
// counters via the V2Ray stats gRPC API, and snapshotting online users
// from the in-process traffic manager.
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/experimental/v2rayapi"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/xbnode/xbnode/internal/panel"
	"github.com/xbnode/xbnode/internal/traffic"
)

// Params carries everything needed to build a sing-box config.
type Params struct {
	ListenIP       string
	Port           int
	ServerName     string
	PaddingScheme  []string
	CertPath       string
	KeyPath        string
	Users          []panel.User
	V2RayAPIListen string
	ClashAPIListen string
	ClashAPISecret string
	LogLevel       string
}

// BuildConfig renders the sing-box JSON config.
func BuildConfig(p Params) ([]byte, error) {
	type sbUser struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	users := make([]sbUser, 0, len(p.Users))
	names := make([]string, 0, len(p.Users))
	for _, u := range p.Users {
		name := panel.UserKey(u.ID)
		users = append(users, sbUser{Name: name, Password: u.UUID})
		names = append(names, name)
	}
	sort.Strings(names)

	listen := p.ListenIP
	if listen == "" {
		listen = "0.0.0.0"
	}
	cfg := map[string]any{
		"log": map[string]any{
			"level":     p.LogLevel,
			"timestamp": true,
		},
		"inbounds": []any{
			map[string]any{
				"type":           "anytls",
				"tag":            "anytls-in",
				"listen":         listen,
				"listen_port":    p.Port,
				"users":          users,
				"padding_scheme": p.PaddingScheme,
				"tls": map[string]any{
					"enabled":          true,
					"server_name":      p.ServerName,
					"certificate_path": p.CertPath,
					"key_path":         p.KeyPath,
				},
			},
		},
		// Fast public DNS with cache + IPv4 preference: avoids slow
		// system resolvers on node servers (a common cause of slow
		// first-byte times through the proxy).
		"dns": map[string]any{
			"servers": []any{
				map[string]any{"type": "udp", "tag": "cf", "server": "1.1.1.1"},
				map[string]any{"type": "udp", "tag": "gg", "server": "8.8.8.8"},
			},
			"strategy": "prefer_ipv4",
			"final":    "cf",
		},
		"outbounds": []any{
			map[string]any{
				"type":            "direct",
				"tag":             "direct",
				"domain_resolver": "cf",
			},
		},
		"route": map[string]any{"final": "direct"},
		"experimental": map[string]any{
			"v2ray_api": map[string]any{
				"listen": p.V2RayAPIListen,
				"stats": map[string]any{
					"enabled": true,
					"users":   names,
				},
			},
			"clash_api": map[string]any{
				"external_controller": p.ClashAPIListen,
				"secret":              p.ClashAPISecret,
			},
		},
	}
	return json.Marshal(cfg)
}

// statsQueryMethod is the gRPC full method for QueryStats. sing-box renames
// its stats service to the v2ray-compatible name at init time, while the
// generated client stub still calls the original name, so we invoke the
// method manually with the correct name.
const statsQueryMethod = "/v2ray.core.app.stats.command.StatsService/QueryStats"

// Manager owns one sing-box instance at a time.
type Manager struct {
	mu      sync.Mutex
	box     *box.Box
	traffic *trafficcontrol.Manager
	conn    *grpc.ClientConn
}

// Running reports whether a box instance is active.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.box != nil
}

// Start builds and starts a new box instance from a JSON config.
// Any previous instance must be stopped first.
func (m *Manager) Start(configJSON []byte, v2rayAPIListen string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.box != nil {
		return fmt.Errorf("core: already running")
	}
	ctx := include.Context(context.Background())
	var opts option.Options
	if err := opts.UnmarshalJSONContext(ctx, configJSON); err != nil {
		return fmt.Errorf("core: parse sing-box config: %w", err)
	}
	instance, err := box.New(box.Options{
		Context: ctx,
		Options: opts,
	})
	if err != nil {
		return fmt.Errorf("core: create sing-box: %w", err)
	}
	if err := instance.Start(); err != nil {
		_ = instance.Close()
		return fmt.Errorf("core: start sing-box: %w", err)
	}
	m.box = instance
	m.traffic = service.PtrFromContext[trafficcontrol.Manager](ctx)

	conn, err := grpc.NewClient(v2rayAPIListen, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("core: dial stats api: %w", err)
	}
	m.conn = conn
	return nil
}

// Stop closes the current box instance.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil {
		_ = m.conn.Close()
		m.conn = nil
	}
	if m.box != nil {
		_ = m.box.Close()
		m.box = nil
	}
	m.traffic = nil
}

// ReadCounters returns absolute per-user counters of the current box
// instance: userKey -> [upload, download] bytes since box start.
func (m *Manager) ReadCounters(ctx context.Context) (map[string]traffic.Pair, error) {
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return map[string]traffic.Pair{}, nil
	}
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp := &v2rayapi.QueryStatsResponse{}
	err := conn.Invoke(qctx, statsQueryMethod, &v2rayapi.QueryStatsRequest{
		Patterns: []string{"user>>>"},
		Reset_:   false,
	}, resp)
	if err != nil {
		return nil, fmt.Errorf("core: query stats: %w", err)
	}
	out := map[string]traffic.Pair{}
	for _, st := range resp.Stat {
		user, dir, ok := parseStatName(st.Name)
		if !ok {
			continue
		}
		p := out[user]
		switch dir {
		case "uplink":
			p[0] = st.Value
		case "downlink":
			p[1] = st.Value
		}
		out[user] = p
	}
	return out, nil
}

// parseStatName parses "user>>>NAME>>>traffic>>>uplink".
func parseStatName(name string) (user, dir string, ok bool) {
	parts := strings.Split(name, ">>>")
	if len(parts) != 4 || parts[0] != "user" || parts[2] != "traffic" {
		return "", "", false
	}
	if parts[3] != "uplink" && parts[3] != "downlink" {
		return "", "", false
	}
	if _, err := strconv.ParseInt(parts[1], 10, 64); err != nil {
		return "", "", false
	}
	return parts[1], parts[3], true
}

// Alive returns currently online source IPs grouped by user key, read from
// the in-process traffic manager (the clash API JSON does not expose the
// user field, so the embedded manager is used instead).
func (m *Manager) Alive() map[string][]string {
	m.mu.Lock()
	tm := m.traffic
	m.mu.Unlock()
	out := map[string][]string{}
	if tm == nil {
		return out
	}
	seen := map[string]map[string]bool{}
	for _, conn := range tm.Connections() {
		user := conn.Metadata.User
		if user == "" {
			continue
		}
		ip := conn.Metadata.Source.Addr.String()
		if ip == "" || ip == "invalid IP" {
			continue
		}
		if seen[user] == nil {
			seen[user] = map[string]bool{}
		}
		if !seen[user][ip] {
			seen[user][ip] = true
			out[user] = append(out[user], ip)
		}
	}
	for u := range out {
		sort.Strings(out[u])
	}
	return out
}
