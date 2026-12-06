package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to the Xboard UniProxy API.
//
// Auth: token / node_id / node_type are passed as query parameters on every
// request (the panel reads them from request params for both GET and POST).
// The token is never logged.
type Client struct {
	baseURL  string
	token    string
	nodeID   string
	nodeType string
	http     *http.Client

	configETag string
	usersETag  string
}

// NewClient creates a UniProxy client.
func NewClient(baseURL, token, nodeID, nodeType string) *Client {
	return &Client{
		baseURL:  baseURL,
		token:    token,
		nodeID:   nodeID,
		nodeType: nodeType,
		http:     &http.Client{Timeout: 30 * time.Second},
	}
}

// ErrNotModified is returned when the panel answers 304 (ETag unchanged).
var ErrNotModified = errors.New("panel: not modified")

func (c *Client) endpointURL(endpoint string) string {
	q := url.Values{}
	q.Set("token", c.token)
	q.Set("node_id", c.nodeID)
	q.Set("node_type", c.nodeType)
	return c.baseURL + "/api/v1/server/UniProxy/" + endpoint + "?" + q.Encode()
}

// sanitize strips the token from error strings (http errors embed the full
// URL including the token query parameter).
func (c *Client) sanitize(err error) error {
	if err == nil {
		return nil
	}
	if c.token == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), c.token, "***"))
}

// get performs a GET with ETag handling. On 304 it returns ErrNotModified.
func (c *Client) get(ctx context.Context, endpoint string, etag *string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpointURL(endpoint), nil)
	if err != nil {
		return nil, c.sanitize(err)
	}
	if etag != nil && *etag != "" {
		req.Header.Set("If-None-Match", *etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("panel GET %s: %w", endpoint, c.sanitize(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, ErrNotModified
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("panel GET %s: read body: %w", endpoint, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("panel GET %s: status %d: %s", endpoint, resp.StatusCode, truncate(body))
	}
	if etag != nil {
		if v := resp.Header.Get("ETag"); v != "" {
			*etag = v
		}
	}
	return body, nil
}

// post performs a POST with a JSON body.
func (c *Client) post(ctx context.Context, endpoint string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpointURL(endpoint), bytes.NewReader(data))
	if err != nil {
		return c.sanitize(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("panel POST %s: %w", endpoint, c.sanitize(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("panel POST %s: status %d: %s", endpoint, resp.StatusCode, truncate(body))
	}
	return nil
}

func truncate(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

// FetchConfig returns the node config, or ErrNotModified when unchanged.
func (c *Client) FetchConfig(ctx context.Context) (*NodeConfig, error) {
	body, err := c.get(ctx, "config", &c.configETag)
	if err != nil {
		return nil, err
	}
	var cfg NodeConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return nil, fmt.Errorf("parse node config: %w", err)
	}
	cfg.Raw = body
	return &cfg, nil
}

// FetchUsers returns the user list, or ErrNotModified when unchanged.
func (c *Client) FetchUsers(ctx context.Context) ([]User, error) {
	body, err := c.get(ctx, "user", &c.usersETag)
	if err != nil {
		return nil, err
	}
	var resp UsersResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse users: %w", err)
	}
	return resp.Users, nil
}

// PushTraffic reports per-user traffic deltas: {"<userId>":[upload, download]}.
func (c *Client) PushTraffic(ctx context.Context, deltas map[string][2]int64) error {
	return c.post(ctx, "push", deltas)
}

// PushAlive reports online source IPs per user: {"<userId>":["1.2.3.4"]}.
func (c *Client) PushAlive(ctx context.Context, alive map[string][]string) error {
	return c.post(ctx, "alive", alive)
}

// FetchAliveList returns the panel-side alive map (for device-limit awareness).
func (c *Client) FetchAliveList(ctx context.Context) (map[string][]string, error) {
	body, err := c.get(ctx, "alivelist", nil)
	if err != nil {
		return nil, err
	}
	var resp AliveListResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse alivelist: %w", err)
	}
	return resp.Alive, nil
}

// PushStatus reports node load status.
func (c *Client) PushStatus(ctx context.Context, st StatusPayload) error {
	return c.post(ctx, "status", st)
}

// UserKey returns the string map key for a user id.
func UserKey(id int64) string {
	return strconv.FormatInt(id, 10)
}
