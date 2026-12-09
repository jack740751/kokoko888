package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testConfigBody = `{
  "protocol": "anytls",
  "listen_ip": "0.0.0.0",
  "server_port": 443,
  "network": null,
  "networkSettings": null,
  "server_name": "alibabacloud.com",
  "tls_settings": {"server_name": "alibabacloud.com", "allow_insecure": true, "ech": {}},
  "padding_scheme": ["stop=8", "0=30-30", "1=100-400"],
  "cert_config": {"domain": "alibabacloud.com", "cert_mode": "self"},
  "base_config": {"push_interval": 45, "pull_interval": 60}
}`

func TestFetchConfigAndETag(t *testing.T) {
	var seenQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.RawQuery
		if r.Header.Get("If-None-Match") == `"abc123"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"abc123"`)
		_, _ = w.Write([]byte(testConfigBody))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok123", "15721", "anytls")
	cfg, err := c.FetchConfig(context.Background())
	if err != nil {
		t.Fatalf("FetchConfig: %v", err)
	}
	if cfg.ServerPort != 443 || cfg.ServerName != "alibabacloud.com" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.BaseConfig.PushInterval != 45 || cfg.BaseConfig.PullInterval != 60 {
		t.Fatalf("unexpected base_config: %+v", cfg.BaseConfig)
	}
	if cfg.CertConfig == nil || cfg.CertConfig.CertMode != "self" {
		t.Fatalf("unexpected cert_config: %+v", cfg.CertConfig)
	}
	if len(cfg.PaddingScheme) != 3 {
		t.Fatalf("unexpected padding_scheme: %v", cfg.PaddingScheme)
	}
	for _, want := range []string{"token=tok123", "node_id=15721", "node_type=anytls"} {
		if !strings.Contains(seenQuery, want) {
			t.Fatalf("query %q missing %q", seenQuery, want)
		}
	}

	// Second fetch must send If-None-Match and surface ErrNotModified.
	_, err = c.FetchConfig(context.Background())
	if !errors.Is(err, ErrNotModified) {
		t.Fatalf("expected ErrNotModified, got %v", err)
	}
}

func TestFetchUsers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"users":[{"id":123,"uuid":"u-1","speed_limit":100,"device_limit":2},{"id":124,"uuid":"u-2","speed_limit":0,"device_limit":0}]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", "1", "anytls")
	users, err := c.FetchUsers(context.Background())
	if err != nil {
		t.Fatalf("FetchUsers: %v", err)
	}
	if len(users) != 2 || users[0].ID != 123 || users[0].UUID != "u-1" || users[0].SpeedLimit != 100 || users[0].DeviceLimit != 2 {
		t.Fatalf("unexpected users: %+v", users)
	}
}

func TestPushTrafficPayload(t *testing.T) {
	var gotPath, gotQuery, gotCT string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotCT = r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"data":true}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", "15721", "anytls")
	err := c.PushTraffic(context.Background(), map[string][2]int64{"123": {100, 200}})
	if err != nil {
		t.Fatalf("PushTraffic: %v", err)
	}
	if gotPath != "/api/v1/server/UniProxy/push" {
		t.Fatalf("path = %s", gotPath)
	}
	if !strings.Contains(gotQuery, "token=tok") {
		t.Fatalf("query missing token: %s", gotQuery)
	}
	if gotCT != "application/json" {
		t.Fatalf("content-type = %s", gotCT)
	}
	var decoded map[string][2]int64
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, gotBody)
	}
	if decoded["123"] != [2]int64{100, 200} {
		t.Fatalf("body = %s", gotBody)
	}
}

func TestPushAlivePayload(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"data":true}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", "1", "anytls")
	if err := c.PushAlive(context.Background(), map[string][]string{"123": {"1.2.3.4"}}); err != nil {
		t.Fatalf("PushAlive: %v", err)
	}
	var decoded map[string][]string
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("body not JSON: %v", err)
	}
	if len(decoded["123"]) != 1 || decoded["123"][0] != "1.2.3.4" {
		t.Fatalf("body = %s", gotBody)
	}
}

func TestPushStatusPayload(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"data":true}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", "1", "anytls")
	err := c.PushStatus(context.Background(), StatusPayload{
		CPU:  12.5,
		Mem:  MemStat{Total: 1000, Used: 400},
		Swap: MemStat{Total: 0, Used: 0},
		Disk: MemStat{Total: 2000, Used: 500},
	})
	if err != nil {
		t.Fatalf("PushStatus: %v", err)
	}
	var decoded StatusPayload
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("body not JSON: %v", err)
	}
	if decoded.CPU != 12.5 || decoded.Mem.Total != 1000 || decoded.Disk.Used != 500 {
		t.Fatalf("decoded = %+v", decoded)
	}
	// Ensure field names match the panel contract exactly.
	for _, want := range []string{`"cpu"`, `"mem"`, `"swap"`, `"disk"`, `"total"`, `"used"`} {
		if !strings.Contains(string(gotBody), want) {
			t.Fatalf("body %s missing %s", gotBody, want)
		}
	}
}

func TestFetchAliveList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"alive":{"123":["1.2.3.4","5.6.7.8"]}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", "1", "anytls")
	alive, err := c.FetchAliveList(context.Background())
	if err != nil {
		t.Fatalf("FetchAliveList: %v", err)
	}
	if len(alive["123"]) != 2 {
		t.Fatalf("alive = %+v", alive)
	}
}

func TestHTTPErrorSurfaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"token error"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "bad", "1", "anytls")
	if _, err := c.FetchConfig(context.Background()); err == nil {
		t.Fatal("expected error on 403")
	}
	if err := c.PushTraffic(context.Background(), map[string][2]int64{}); err == nil {
		t.Fatal("expected error on 403 push")
	}
}

func TestParseVMessNodeConfigVariants(t *testing.T) {
	bodies := []string{
		// tcp, legacy camelCase tls_settings
		`{"protocol":"vmess","listen_ip":"0.0.0.0","server_port":8888,"network":"tcp","networkSettings":null,"tls":0,"tls_settings":{"serverName":null,"allowInsecure":"0"},"multiplex":null,"base_config":{"push_interval":45,"pull_interval":60}}`,
		// ws + tls, headers host, network_settings object
		`{"protocol":"vmess","server_port":443,"network":"ws","networkSettings":{"path":"/ray","headers":{"Host":"hkhk1.example.com"}},"tls":1,"tls_settings":null}`,
		// ws + tls, empty-array networkSettings, ech + multiplex
		`{"protocol":"vmess","server_port":443,"network":"ws","networkSettings":[],"tls":1,"tls_settings":{"server_name":"any.example.com","allow_insecure":false,"ech":{"enabled":true,"key":"KEY"}},"multiplex":{"enabled":true,"protocol":"smux","max_connections":4,"padding":false,"brutal":{"enabled":false,"up_mbps":100,"down_mbps":100}}}`,
		// grpc serviceName
		`{"protocol":"vmess","server_port":8443,"network":"grpc","networkSettings":{"serviceName":"GunService"},"tls":1,"tls_settings":{"server_name":"g.example.com","allow_insecure":true}}`,
		// h2 host as list
		`{"protocol":"vmess","server_port":8443,"network":"h2","networkSettings":{"path":"/h2","host":["a.example.com","b.example.com"]},"tls":1}`,
		// tcp http header camouflage
		`{"protocol":"vmess","server_port":8888,"network":"tcp","networkSettings":{"header":{"type":"http","request":{"path":["/"],"headers":{"Host":["www.example.com"]}}}},"tls":0}`,
	}
	for i, body := range bodies {
		var cfg NodeConfig
		if err := json.Unmarshal([]byte(body), &cfg); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if cfg.Protocol != "vmess" {
			t.Fatalf("case %d protocol=%q", i, cfg.Protocol)
		}
		switch i {
		case 0:
			if cfg.TLS != 0 || cfg.Network != "tcp" || cfg.NetworkSettings != nil && cfg.NetworkSettings.Path != "" {
				t.Fatalf("case 0: %+v", cfg)
			}
		case 1:
			if cfg.TLS != 1 || cfg.NetworkSettings.Path != "/ray" ||
				cfg.NetworkSettings.Headers["Host"][0] != "hkhk1.example.com" {
				t.Fatalf("case 1: %+v", cfg.NetworkSettings)
			}
		case 2:
			if cfg.TLSSettings.ServerName != "any.example.com" ||
				cfg.TLSSettings.ECH == nil || !cfg.TLSSettings.ECH.Enabled ||
				cfg.Multiplex == nil || !cfg.Multiplex.Enabled {
				t.Fatalf("case 2: %+v", cfg)
			}
		case 3:
			if cfg.NetworkSettings.ServiceName != "GunService" || !cfg.TLSSettings.AllowInsecure {
				t.Fatalf("case 3: %+v", cfg)
			}
		case 4:
			if len(cfg.NetworkSettings.Host) != 2 {
				t.Fatalf("case 4 host=%v", cfg.NetworkSettings.Host)
			}
		case 5:
			if cfg.NetworkSettings.Header == nil || cfg.NetworkSettings.Header.Type != "http" {
				t.Fatalf("case 5 header=%+v", cfg.NetworkSettings.Header)
			}
		}
	}
}

func TestParseCertConfig(t *testing.T) {
	body := `{"protocol":"vmess","server_port":443,"network":"ws","tls":1,` +
		`"cert_config":{"domain":"node.example.com","cert_mode":"dns","email":"a@example.com",` +
		`"dns_provider":"cloudflare","dns_env":{"CF_API_TOKEN":"tok"}}}`
	var cfg NodeConfig
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatal(err)
	}
	cc := cfg.CertConfig
	if cc == nil || cc.CertMode != "dns" || cc.Domain != "node.example.com" ||
		cc.DNSProvider != "cloudflare" || cc.DNSEnv["CF_API_TOKEN"] != "tok" {
		t.Fatalf("cert_config=%+v", cc)
	}
}
