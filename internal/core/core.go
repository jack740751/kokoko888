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
	// Protocol is the panel node type: "anytls" (default) or "vmess".
	Protocol string
	ListenIP string
	Port     int
	// ServerName is the TLS SNI / cert domain.
	ServerName    string
	PaddingScheme []string
	CertPath      string
	KeyPath       string
	Users         []panel.User
	// VMess transport settings from the panel.
	Network         string
	NetworkSettings *panel.NetworkSettings
	// TLSEnabled follows the panel tls flag (VMess). AnyTLS always uses TLS.
	TLSEnabled bool
	// ECHKey is the panel ECH key PEM (VMess+TLS), empty = no ECH.
	ECHKey    string
	Multiplex *panel.Multiplex
	// ACME, when set, makes sing-box obtain/renew a real certificate
	// via ACME instead of using CertPath/KeyPath.
	ACME           *ACMEParams
	V2RayAPIListen string
	ClashAPIListen string
	ClashAPISecret string
	LogLevel       string
	// AliveTracking enables the clash API traffic manager for
	// online-IP reporting. Off by default (less per-conn overhead).
	AliveTracking bool
}

// BuildConfig renders the sing-box JSON config.
func BuildConfig(p Params) ([]byte, error) {
	names := make([]string, 0, len(p.Users))
	for _, u := range p.Users {
		names = append(names, panel.UserKey(u.ID))
	}
	sort.Strings(names)

	listen := p.ListenIP
	if listen == "" {
		listen = "0.0.0.0"
	}
	inbound, err := buildInbound(p, listen)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{
		"log": map[string]any{
			"level":     p.LogLevel,
			"timestamp": true,
		},
		"inbounds": []any{inbound},
		"outbounds": []any{
			map[string]any{"type": "direct", "tag": "direct"},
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
		},
	}
	if p.AliveTracking {
		cfg["experimental"].(map[string]any)["clash_api"] = map[string]any{
			"external_controller": p.ClashAPIListen,
			"secret":              p.ClashAPISecret,
		}
	}
	return json.Marshal(cfg)
}

func buildInbound(p Params, listen string) (map[string]any, error) {
	switch strings.ToLower(p.Protocol) {
	case "", "anytls":
		type sbUser struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		users := make([]sbUser, 0, len(p.Users))
		for _, u := range p.Users {
			users = append(users, sbUser{Name: panel.UserKey(u.ID), Password: u.UUID})
		}
		tls, err := tlsOptions(p)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"type":           "anytls",
			"tag":            "anytls-in",
			"listen":         listen,
			"listen_port":    p.Port,
			"users":          users,
			"padding_scheme": p.PaddingScheme,
			"tls":            tls,
		}, nil
	case "vmess":
		return buildVMessInbound(p, listen)
	default:
		return nil, fmt.Errorf("core: unsupported protocol %q", p.Protocol)
	}
}

// ACMEParams carries sing-box built-in ACME settings. Certificates and
// the ACME account are persisted under DataDir so restarts reuse them
// instead of re-issuing (Let's Encrypt rate limits).
type ACMEParams struct {
	Domain  string
	Email   string
	DataDir string
	// DNSProvider: "" = HTTP-01/TLS-ALPN challenge; "cloudflare",
	// "alidns" or "acmedns" = DNS-01 with DNSEnv credentials.
	DNSProvider string
	DNSEnv      map[string]string
}

func tlsOptions(p Params) (map[string]any, error) {
	tls := map[string]any{
		"enabled":     true,
		"server_name": p.ServerName,
	}
	if p.ACME != nil {
		acme, err := acmeOptions(p.ACME)
		if err != nil {
			return nil, err
		}
		tls["acme"] = acme
	} else {
		tls["certificate_path"] = p.CertPath
		tls["key_path"] = p.KeyPath
	}
	if strings.TrimSpace(p.ECHKey) != "" {
		lines := []string{}
		for _, line := range strings.Split(strings.ReplaceAll(p.ECHKey, `\n`, "\n"), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			tls["ech"] = map[string]any{"enabled": true, "key": lines}
		}
	}
	return tls, nil
}

func acmeOptions(a *ACMEParams) (map[string]any, error) {
	if a.Domain == "" {
		return nil, fmt.Errorf("core: acme domain is required")
	}
	acme := map[string]any{
		"domain":              []string{a.Domain},
		"data_directory":      a.DataDir,
		"default_server_name": a.Domain,
	}
	if a.Email != "" {
		acme["email"] = a.Email
	}
	switch strings.ToLower(a.DNSProvider) {
	case "", "http":
		// HTTP-01 + TLS-ALPN-01 challenges (sing-box defaults).
	case "cloudflare":
		token := firstEnv(a.DNSEnv, "CF_API_TOKEN", "CLOUDFLARE_API_TOKEN", "api_token", "CF_Token")
		if token == "" {
			return nil, fmt.Errorf("core: acme dns cloudflare: missing api token in dns_env")
		}
		acme["dns01_challenge"] = map[string]any{
			"provider":  "cloudflare",
			"api_token": token,
		}
	case "alidns", "aliyun":
		id := firstEnv(a.DNSEnv, "ALICLOUD_ACCESS_KEY", "ALIYUN_ACCESS_KEY_ID", "access_key_id")
		secret := firstEnv(a.DNSEnv, "ALICLOUD_SECRET_KEY", "ALIYUN_ACCESS_KEY_SECRET", "access_key_secret")
		if id == "" || secret == "" {
			return nil, fmt.Errorf("core: acme dns alidns: missing access key in dns_env")
		}
		acme["dns01_challenge"] = map[string]any{
			"provider":          "alidns",
			"access_key_id":     id,
			"access_key_secret": secret,
		}
	case "acmedns":
		acme["dns01_challenge"] = map[string]any{
			"provider":   "acmedns",
			"username":   firstEnv(a.DNSEnv, "ACMEDNS_USERNAME", "username"),
			"password":   firstEnv(a.DNSEnv, "ACMEDNS_PASSWORD", "password"),
			"subdomain":  firstEnv(a.DNSEnv, "ACMEDNS_SUBDOMAIN", "subdomain"),
			"server_url": firstEnv(a.DNSEnv, "ACMEDNS_SERVER_URL", "server_url"),
		}
	default:
		return nil, fmt.Errorf("core: acme dns provider %q not supported by sing-box (cloudflare/alidns/acmedns)", a.DNSProvider)
	}
	return acme, nil
}

func firstEnv(env map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := env[k]; v != "" {
			return v
		}
	}
	return ""
}

// buildVMessInbound renders a sing-box vmess inbound for every transport
// the panel can describe: tcp (plain), ws, grpc, h2 (http), httpupgrade
// and quic, with optional TLS, ECH and multiplex. alterId is 0 (AEAD),
// matching the panel subscription builder ("aid":"0").
func buildVMessInbound(p Params, listen string) (map[string]any, error) {
	type sbUser struct {
		Name    string `json:"name"`
		UUID    string `json:"uuid"`
		AlterID int    `json:"alterId"`
	}
	users := make([]sbUser, 0, len(p.Users))
	for _, u := range p.Users {
		users = append(users, sbUser{Name: panel.UserKey(u.ID), UUID: u.UUID, AlterID: 0})
	}
	in := map[string]any{
		"type":        "vmess",
		"tag":         "vmess-in",
		"listen":      listen,
		"listen_port": p.Port,
		"users":       users,
	}
	transport, err := vmessTransport(p.Network, p.NetworkSettings)
	if err != nil {
		return nil, err
	}
	if transport != nil {
		in["transport"] = transport
	}
	if p.TLSEnabled {
		tls, err := tlsOptions(p)
		if err != nil {
			return nil, err
		}
		in["tls"] = tls
	}
	if mux := multiplexOptions(p.Multiplex); mux != nil {
		in["multiplex"] = mux
	}
	return in, nil
}

func vmessTransport(network string, ns *panel.NetworkSettings) (map[string]any, error) {
	if ns == nil {
		ns = &panel.NetworkSettings{}
	}
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "", "tcp", "raw":
		if ns.Header != nil && ns.Header.Type != "" && ns.Header.Type != "none" {
			// v2ray TCP HTTP-header camouflage has no sing-box
			// equivalent; clients configured for it cannot connect
			// to a plain TCP inbound, so fail loudly instead of
			// silently serving the wrong wire format.
			return nil, fmt.Errorf("core: vmess tcp header camouflage (%s) is not supported by sing-box", ns.Header.Type)
		}
		return nil, nil
	case "ws", "websocket":
		path, earlyData := splitEarlyData(ns.Path)
		tr := map[string]any{"type": "ws"}
		if path != "" {
			tr["path"] = path
		}
		if len(ns.Headers) > 0 {
			tr["headers"] = ns.Headers
		}
		if earlyData > 0 {
			tr["max_early_data"] = earlyData
			tr["early_data_header_name"] = "Sec-WebSocket-Protocol"
		}
		return tr, nil
	case "grpc":
		tr := map[string]any{"type": "grpc"}
		if ns.ServiceName != "" {
			tr["service_name"] = ns.ServiceName
		}
		return tr, nil
	case "h2", "http":
		tr := map[string]any{"type": "http"}
		if len(ns.Host) > 0 {
			tr["host"] = ns.Host
		}
		if ns.Path != "" {
			tr["path"] = ns.Path
		}
		if len(ns.Headers) > 0 {
			tr["headers"] = ns.Headers
		}
		return tr, nil
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade"}
		if len(ns.Host) > 0 {
			tr["host"] = ns.Host[0]
		}
		if ns.Path != "" {
			tr["path"] = ns.Path
		}
		if len(ns.Headers) > 0 {
			tr["headers"] = ns.Headers
		}
		return tr, nil
	case "quic":
		return map[string]any{"type": "quic"}, nil
	default:
		// xhttp, kcp, splithttp etc. have no sing-box transport.
		return nil, fmt.Errorf("core: vmess network %q is not supported by sing-box", network)
	}
}

// splitEarlyData extracts ?ed=N (ws early data) from a path.
func splitEarlyData(path string) (string, int) {
	i := strings.Index(path, "?")
	if i < 0 {
		return path, 0
	}
	base, query := path[:i], path[i+1:]
	kept := []string{}
	ed := 0
	for _, kv := range strings.Split(query, "&") {
		if strings.HasPrefix(kv, "ed=") {
			ed, _ = strconv.Atoi(strings.TrimPrefix(kv, "ed="))
			continue
		}
		if kv != "" {
			kept = append(kept, kv)
		}
	}
	if len(kept) > 0 {
		base += "?" + strings.Join(kept, "&")
	}
	return base, ed
}

func multiplexOptions(m *panel.Multiplex) map[string]any {
	if m == nil || !m.Enabled {
		return nil
	}
	// Inbound mux in sing-box only takes enabled/padding/brutal;
	// protocol and max_connections are client-side settings.
	mux := map[string]any{"enabled": true}
	if m.Padding {
		mux["padding"] = true
	}
	if m.Brutal != nil && m.Brutal.Enabled {
		mux["brutal"] = map[string]any{
			"enabled":   true,
			"up_mbps":   m.Brutal.UpMbps,
			"down_mbps": m.Brutal.DownMbps,
		}
	}
	return mux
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
	gate    *sniGate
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

// StartGate fronts the running inbound with the SNI gate: public
// listenAddr forwards only ClientHellos whose SNI matches sni to the
// internal upstream address. Call after Start.
func (m *Manager) StartGate(listenAddr, upstream, sni string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, err := startSNIGate(listenAddr, upstream, sni)
	if err != nil {
		return fmt.Errorf("core: sni gate: %w", err)
	}
	m.gate = g
	return nil
}

// Stop closes the current box instance.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gate != nil {
		m.gate.close()
		m.gate = nil
	}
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
