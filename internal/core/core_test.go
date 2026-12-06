package core

import (
	"encoding/json"
	"testing"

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
