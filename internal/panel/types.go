// Package panel implements the Xboard UniProxy node API client.
package panel

import "encoding/json"

// NodeConfig mirrors GET /api/v1/server/UniProxy/config for anytls nodes.
type NodeConfig struct {
	Protocol        string          `json:"protocol"`
	ListenIP        string          `json:"listen_ip"`
	ServerPort      int             `json:"server_port"`
	Network         json.RawMessage `json:"network"`
	NetworkSettings json.RawMessage `json:"networkSettings"`
	ServerName      string          `json:"server_name"`
	TLSSettings     TLSSettings     `json:"tls_settings"`
	PaddingScheme   []string        `json:"padding_scheme"`
	CertConfig      *CertConfig     `json:"cert_config"`
	BaseConfig      BaseConfig      `json:"base_config"`
	// Raw keeps the original body for change detection hashing.
	Raw json.RawMessage `json:"-"`
}

// TLSSettings mirrors the panel tls_settings object.
type TLSSettings struct {
	ServerName    string          `json:"server_name"`
	AllowInsecure bool            `json:"allow_insecure"`
	ECH           json.RawMessage `json:"ech"`
}

// CertConfig mirrors the panel cert_config object.
type CertConfig struct {
	Domain   string `json:"domain"`
	CertMode string `json:"cert_mode"`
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
