package core

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"

	"github.com/xbnode/xbnode/internal/panel"
)

func TestBuildConfig(t *testing.T) {
	data, err := BuildConfig(Params{
		ListenIP:       "0.0.0.0",
		Port:           8443,
		ServerName:     "alibabacloud.com",
		PaddingScheme:  []string{"stop=8", "0=30-30"},
		CertPath:       "/tmp/cert.pem",
		KeyPath:        "/tmp/key.pem",
		Users:          []panel.User{{ID: 42, UUID: "uuid-42"}},
		V2RayAPIListen: "127.0.0.1:10085",
		ClashAPIListen: "127.0.0.1:9090",
		LogLevel:       "info",
	})
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	inbounds := cfg["inbounds"].([]any)
	in := inbounds[0].(map[string]any)
	if in["type"] != "anytls" || in["listen_port"] != float64(8443) {
		t.Fatalf("inbound = %v", in)
	}
	users := in["users"].([]any)
	u := users[0].(map[string]any)
	if u["name"] != "42" || u["password"] != "uuid-42" {
		t.Fatalf("user = %v", u)
	}
	exp := cfg["experimental"].(map[string]any)
	stats := exp["v2ray_api"].(map[string]any)["stats"].(map[string]any)
	if stats["enabled"] != true {
		t.Fatalf("stats = %v", stats)
	}
	statUsers := stats["users"].([]any)
	if len(statUsers) != 1 || statUsers[0] != "42" {
		t.Fatalf("stats users = %v", statUsers)
	}
}

func TestParseStatName(t *testing.T) {
	user, dir, ok := parseStatName("user>>>123>>>traffic>>>uplink")
	if !ok || user != "123" || dir != "uplink" {
		t.Fatalf("got %q %q %v", user, dir, ok)
	}
	user, dir, ok = parseStatName("user>>>123>>>traffic>>>downlink")
	if !ok || dir != "downlink" {
		t.Fatalf("got %q %q %v", user, dir, ok)
	}
	for _, bad := range []string{
		"inbound>>>anytls-in>>>traffic>>>uplink",
		"user>>>abc>>>traffic>>>uplink",
		"user>>>123>>>traffic>>>sideways",
		"garbage",
	} {
		if _, _, ok := parseStatName(bad); ok {
			t.Fatalf("expected !ok for %q", bad)
		}
	}
}

func vmessParams() Params {
	return Params{
		Protocol:       "vmess",
		ListenIP:       "0.0.0.0",
		Port:           8888,
		ServerName:     "example.com",
		CertPath:       "/tmp/cert.pem",
		KeyPath:        "/tmp/key.pem",
		Users:          []panel.User{{ID: 7, UUID: "11111111-2222-3333-4444-555555555555"}},
		V2RayAPIListen: "127.0.0.1:10085",
		LogLevel:       "warn",
	}
}

func inboundOf(t *testing.T, p Params) map[string]any {
	t.Helper()
	data, err := BuildConfig(p)
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	return cfg["inbounds"].([]any)[0].(map[string]any)
}

func TestBuildConfigVMessTransports(t *testing.T) {
	cases := []struct {
		name    string
		network string
		ns      *panel.NetworkSettings
		tls     bool
		wantTr  string // "" = no transport
		check   func(t *testing.T, tr map[string]any)
	}{
		{"tcp plain", "tcp", nil, false, "", nil},
		{"tcp empty network", "", nil, false, "", nil},
		{"tcp tls", "tcp", nil, true, "", nil},
		{"ws", "ws", &panel.NetworkSettings{Path: "/ray", Headers: map[string][]string{"Host": {"cdn.example.com"}}}, false, "ws",
			func(t *testing.T, tr map[string]any) {
				if tr["path"] != "/ray" {
					t.Fatalf("path=%v", tr["path"])
				}
				if tr["headers"].(map[string]any)["Host"].([]any)[0] != "cdn.example.com" {
					t.Fatalf("headers=%v", tr["headers"])
				}
			}},
		{"ws tls early data", "ws", &panel.NetworkSettings{Path: "/ray?ed=2048"}, true, "ws",
			func(t *testing.T, tr map[string]any) {
				if tr["path"] != "/ray" || tr["max_early_data"] != float64(2048) {
					t.Fatalf("tr=%v", tr)
				}
			}},
		{"grpc", "grpc", &panel.NetworkSettings{ServiceName: "GunService"}, true, "grpc",
			func(t *testing.T, tr map[string]any) {
				if tr["service_name"] != "GunService" {
					t.Fatalf("tr=%v", tr)
				}
			}},
		{"h2", "h2", &panel.NetworkSettings{Path: "/h2", Host: []string{"a.example.com", "b.example.com"}}, true, "http",
			func(t *testing.T, tr map[string]any) {
				if tr["path"] != "/h2" || len(tr["host"].([]any)) != 2 {
					t.Fatalf("tr=%v", tr)
				}
			}},
		{"httpupgrade", "httpupgrade", &panel.NetworkSettings{Path: "/up", Host: []string{"up.example.com"}}, false, "httpupgrade",
			func(t *testing.T, tr map[string]any) {
				if tr["host"] != "up.example.com" || tr["path"] != "/up" {
					t.Fatalf("tr=%v", tr)
				}
			}},
		{"quic", "quic", nil, true, "quic", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := vmessParams()
			p.Network, p.NetworkSettings, p.TLSEnabled = c.network, c.ns, c.tls
			in := inboundOf(t, p)
			if in["type"] != "vmess" || in["listen_port"] != float64(8888) {
				t.Fatalf("inbound=%v", in)
			}
			u := in["users"].([]any)[0].(map[string]any)
			if u["name"] != "7" || u["uuid"] != "11111111-2222-3333-4444-555555555555" || u["alterId"] != float64(0) {
				t.Fatalf("user=%v", u)
			}
			tr, hasTr := in["transport"].(map[string]any)
			if c.wantTr == "" && hasTr {
				t.Fatalf("unexpected transport %v", tr)
			}
			if c.wantTr != "" {
				if !hasTr || tr["type"] != c.wantTr {
					t.Fatalf("transport=%v want type %s", in["transport"], c.wantTr)
				}
				if c.check != nil {
					c.check(t, tr)
				}
			}
			_, hasTLS := in["tls"]
			if hasTLS != c.tls {
				t.Fatalf("tls present=%v want %v", hasTLS, c.tls)
			}
		})
	}
}

func TestBuildConfigVMessMultiplexAndECH(t *testing.T) {
	p := vmessParams()
	p.Network, p.TLSEnabled = "ws", true
	p.ECHKey = "-----BEGIN ECH KEYS-----\nabc\n-----END ECH KEYS-----"
	p.Multiplex = &panel.Multiplex{Enabled: true, Protocol: "smux", MaxConnections: 4, Padding: true}
	p.Multiplex.Brutal = &struct {
		Enabled  bool `json:"enabled"`
		UpMbps   int  `json:"up_mbps"`
		DownMbps int  `json:"down_mbps"`
	}{Enabled: true, UpMbps: 100, DownMbps: 200}
	in := inboundOf(t, p)
	mux := in["multiplex"].(map[string]any)
	if mux["enabled"] != true || mux["padding"] != true {
		t.Fatalf("mux=%v", mux)
	}
	if mux["brutal"].(map[string]any)["down_mbps"] != float64(200) {
		t.Fatalf("brutal=%v", mux["brutal"])
	}
	ech := in["tls"].(map[string]any)["ech"].(map[string]any)
	if ech["enabled"] != true || len(ech["key"].([]any)) != 3 {
		t.Fatalf("ech=%v", ech)
	}
}

func TestBuildConfigVMessUnsupported(t *testing.T) {
	for _, network := range []string{"xhttp", "kcp", "splithttp"} {
		p := vmessParams()
		p.Network = network
		if _, err := BuildConfig(p); err == nil {
			t.Fatalf("network %s: expected error", network)
		}
	}
	p := vmessParams()
	p.Network = "tcp"
	p.NetworkSettings = &panel.NetworkSettings{Header: &panel.TCPHeader{Type: "http"}}
	if _, err := BuildConfig(p); err == nil {
		t.Fatal("tcp http header camouflage: expected error")
	}
}

// Every generated config must parse as a real sing-box config.
func TestBuildConfigParsesWithSingBox(t *testing.T) {
	for _, network := range []string{"tcp", "ws", "grpc", "h2", "httpupgrade", "quic"} {
		for _, tls := range []bool{false, true} {
			p := vmessParams()
			p.Network, p.TLSEnabled = network, tls
			p.NetworkSettings = &panel.NetworkSettings{
				Path: "/ray", ServiceName: "GunService",
				Host:    []string{"example.com"},
				Headers: map[string][]string{"Host": {"example.com"}},
			}
			data, err := BuildConfig(p)
			if err != nil {
				t.Fatalf("%s tls=%v: %v", network, tls, err)
			}
			var opts option.Options
			if err := opts.UnmarshalJSONContext(include.Context(context.Background()), data); err != nil {
				t.Fatalf("%s tls=%v parse: %v", network, tls, err)
			}
		}
	}
}

func TestBuildConfigVMessACME(t *testing.T) {
	// ws+TLS with ACME HTTP-01
	p := vmessParams()
	p.Network, p.TLSEnabled = "ws", true
	p.NetworkSettings = &panel.NetworkSettings{Path: "/ray"}
	p.ACME = &ACMEParams{Domain: "node.example.com", Email: "a@example.com", DataDir: "/etc/xbnode/x/data/acme"}
	in := inboundOf(t, p)
	tls := in["tls"].(map[string]any)
	if _, hasCert := tls["certificate_path"]; hasCert {
		t.Fatalf("acme mode must not set certificate_path: %v", tls)
	}
	acme := tls["acme"].(map[string]any)
	if acme["domain"].([]any)[0] != "node.example.com" ||
		acme["data_directory"] != "/etc/xbnode/x/data/acme" ||
		acme["email"] != "a@example.com" {
		t.Fatalf("acme=%v", acme)
	}
	if _, hasDNS := acme["dns01_challenge"]; hasDNS {
		t.Fatalf("http mode must not set dns01_challenge: %v", acme)
	}

	// DNS-01 cloudflare / alidns credential mapping
	for provider, env := range map[string]map[string]string{
		"cloudflare": {"CF_API_TOKEN": "tok"},
		"alidns":     {"ALICLOUD_ACCESS_KEY": "id", "ALICLOUD_SECRET_KEY": "sec"},
	} {
		p.ACME = &ACMEParams{Domain: "node.example.com", DataDir: "/tmp/acme", DNSProvider: provider, DNSEnv: env}
		in = inboundOf(t, p)
		dns := in["tls"].(map[string]any)["acme"].(map[string]any)["dns01_challenge"].(map[string]any)
		if dns["provider"] != provider {
			t.Fatalf("%s dns=%v", provider, dns)
		}
	}
	// missing credentials / unknown provider / missing domain error out
	p.ACME = &ACMEParams{Domain: "node.example.com", DNSProvider: "cloudflare"}
	if _, err := BuildConfig(p); err == nil {
		t.Fatal("cloudflare without token: expected error")
	}
	p.ACME = &ACMEParams{Domain: "node.example.com", DNSProvider: "route53"}
	if _, err := BuildConfig(p); err == nil {
		t.Fatal("unknown dns provider: expected error")
	}
	p.ACME = &ACMEParams{}
	if _, err := BuildConfig(p); err == nil {
		t.Fatal("acme without domain: expected error")
	}
}
