// Package panel implements the Xboard UniProxy node API client.
package panel

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// NodeConfig mirrors GET /api/v1/server/UniProxy/config.
//
// The panel assembles it in ServerService::buildNodeConfig: common fields
// (protocol/listen_ip/server_port/network/networkSettings) plus
// protocol-specific ones. VMess adds tls (int), tls_settings and multiplex;
// AnyTLS adds server_name, tls_settings and padding_scheme.
type NodeConfig struct {
	Protocol        string           `json:"protocol"`
	ListenIP        string           `json:"listen_ip"`
	ServerPort      int              `json:"server_port"`
	Network         string           `json:"network"`
	NetworkSettings *NetworkSettings `json:"networkSettings"`
	ServerName      string           `json:"server_name"`
	// TLS is the panel tls flag (VMess/VLESS/Trojan): 0=off, 1=TLS.
	TLS           int         `json:"tls"`
	TLSSettings   TLSSettings `json:"tls_settings"`
	Multiplex     *Multiplex  `json:"multiplex"`
	PaddingScheme []string    `json:"padding_scheme"`
	CertConfig    *CertConfig `json:"cert_config"`
	BaseConfig    BaseConfig  `json:"base_config"`
	// Raw keeps the original body for change detection hashing.
	Raw json.RawMessage `json:"-"`
}

// NetworkSettings mirrors protocol_settings.network_settings. The panel
// stores it as free-form JSON edited in the admin UI, so every field is
// optional and several shapes occur in the wild: null, [], or an object
// with path/headers/host/serviceName/header keys (see the panel's
// Protocols\General subscription builder for the canonical keys).
type NetworkSettings struct {
	// Path is the ws/h2/httpupgrade/xhttp path.
	Path string `json:"path"`
	// Host is the h2/httpupgrade host; string or list in panel data.
	Host []string `json:"-"`
	// Headers are extra transport headers (ws Host header lives here).
	Headers map[string][]string `json:"-"`
	// ServiceName is the gRPC service name.
	ServiceName string `json:"serviceName"`
	// Header is the TCP HTTP-header camouflage config (v2ray style).
	Header *TCPHeader `json:"header"`
}

// TCPHeader mirrors network_settings.header for tcp+http camouflage.
type TCPHeader struct {
	Type    string `json:"type"`
	Request struct {
		Path    []string            `json:"path"`
		Headers map[string][]string `json:"-"`
	} `json:"request"`
}

// UnmarshalJSON tolerates null, [] and the object form.
func (n *NetworkSettings) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" || string(data) == "[]" {
		return nil
	}
	var raw struct {
		Path        string          `json:"path"`
		Host        json.RawMessage `json:"host"`
		Headers     json.RawMessage `json:"headers"`
		ServiceName string          `json:"serviceName"`
		Header      json.RawMessage `json:"header"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	n.Path = raw.Path
	n.ServiceName = raw.ServiceName
	n.Host = parseStringList(raw.Host)
	n.Headers = parseHeaders(raw.Headers)
	if len(raw.Header) > 0 && string(raw.Header) != "null" {
		var h struct {
			Type    string `json:"type"`
			Request struct {
				Path    json.RawMessage `json:"path"`
				Headers json.RawMessage `json:"headers"`
			} `json:"request"`
		}
		if err := json.Unmarshal(raw.Header, &h); err == nil {
			th := &TCPHeader{Type: h.Type}
			th.Request.Path = parseStringList(h.Request.Path)
			th.Request.Headers = parseHeaders(h.Request.Headers)
			n.Header = th
		}
	}
	return nil
}

// parseStringList accepts "a", ["a","b"] or null.
func parseStringList(data json.RawMessage) []string {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		if single == "" {
			return nil
		}
		return []string{single}
	}
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		return list
	}
	return nil
}

// parseHeaders accepts {"Host":"a"} and {"Host":["a","b"]}.
func parseHeaders(data json.RawMessage) map[string][]string {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	out := make(map[string][]string, len(raw))
	for k, v := range raw {
		if vals := parseStringList(v); len(vals) > 0 {
			out[k] = vals
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// TLSSettings mirrors the panel tls_settings object. Both snake_case
// (current panel) and camelCase (legacy rows) keys occur, and
// allow_insecure may be bool, string or int.
type TLSSettings struct {
	ServerName    string
	AllowInsecure bool
	ECH           *ECHSettings
}

// ECHSettings mirrors tls_settings.ech.
type ECHSettings struct {
	Enabled bool   `json:"enabled"`
	Key     string `json:"key"`
	KeyPath string `json:"key_path"`
}

// UnmarshalJSON tolerates null and both key spellings.
func (t *TLSSettings) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, key := range []string{"server_name", "serverName"} {
		if v, ok := raw[key]; ok {
			_ = json.Unmarshal(v, &t.ServerName)
			if t.ServerName != "" {
				break
			}
		}
	}
	for _, key := range []string{"allow_insecure", "allowInsecure"} {
		if v, ok := raw[key]; ok {
			t.AllowInsecure = parseLooseBool(v)
			break
		}
	}
	if v, ok := raw["ech"]; ok && string(bytes.TrimSpace(v)) != "null" {
		var ech ECHSettings
		if err := json.Unmarshal(v, &ech); err == nil {
			t.ECH = &ech
		}
	}
	return nil
}

func parseLooseBool(data json.RawMessage) bool {
	s := strings.Trim(strings.TrimSpace(string(data)), `"`)
	if b, err := strconv.ParseBool(s); err == nil {
		return b
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n != 0
	}
	return false
}

// Multiplex mirrors protocol_settings.multiplex (sing-box mux settings).
type Multiplex struct {
	Enabled        bool   `json:"enabled"`
	Protocol       string `json:"protocol"`
	MaxConnections int    `json:"max_connections"`
	Padding        bool   `json:"padding"`
	Brutal         *struct {
		Enabled  bool `json:"enabled"`
		UpMbps   int  `json:"up_mbps"`
		DownMbps int  `json:"down_mbps"`
	} `json:"brutal"`
}

// CertConfig mirrors the panel cert_config object. cert_mode is one of
// none/self/http/dns/file (panel admin UI); http and dns are ACME modes,
// dns uses dns_provider + dns_env credentials, file carries PEM content.
type CertConfig struct {
	Domain      string            `json:"domain"`
	CertMode    string            `json:"cert_mode"`
	Email       string            `json:"email"`
	DNSProvider string            `json:"dns_provider"`
	DNSEnv      map[string]string `json:"dns_env"`
	CertContent string            `json:"cert_content"`
	KeyContent  string            `json:"key_content"`
}

// BaseConfig carries panel-driven sync intervals (seconds).
type BaseConfig struct {
	PushInterval int `json:"push_interval"`
	PullInterval int `json:"pull_interval"`
}

// User mirrors one entry of GET /api/v1/server/UniProxy/user.
type User struct {
	ID          int64  `json:"id"`
	UUID        string `json:"uuid"`
	SpeedLimit  int    `json:"speed_limit"`  // Mbps, 0 = unlimited
	DeviceLimit int    `json:"device_limit"` // 0 = unlimited
}

// UsersResponse wraps the user list response.
type UsersResponse struct {
	Users []User `json:"users"`
}

// AliveListResponse wraps GET /alivelist.
type AliveListResponse struct {
	Alive map[string][]string `json:"alive"`
}

// StatusPayload is the POST /status body.
type StatusPayload struct {
	CPU  float64 `json:"cpu"`
	Mem  MemStat `json:"mem"`
	Swap MemStat `json:"swap"`
	Disk MemStat `json:"disk"`
}

// MemStat is a total/used pair in bytes.
type MemStat struct {
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}
