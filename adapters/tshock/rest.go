package tshock

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RestClient calls TShock's built-in HTTP REST API while redacting tokens from all errors.
type RestClient struct {
	BaseURL string
	Token   string
	Timeout time.Duration
	Client  *http.Client
}

type ServerStatus struct {
	Name          string `json:"name"`
	ServerVersion string `json:"serverversion"`
	Port          int    `json:"port"`
	PlayerCount   int    `json:"playercount"`
	MaxPlayers    int    `json:"maxplayers"`
	World         string `json:"world"`
	Uptime        string `json:"uptime"`
}

// Player deliberately omits IP addresses to avoid leaking or persisting private addresses.
type Player struct {
	Nickname string `json:"nickname"`
	Username string `json:"username"`
	Group    string `json:"group"`
	Active   bool   `json:"active"`
	State    int    `json:"state"`
	Team     int    `json:"team"`
}

type apiEnvelope struct {
	Status   flexString      `json:"status"`
	Error    string          `json:"error"`
	Response json.RawMessage `json:"response"`
}

// flexString accepts either JSON string ("200") or number (200) returned across TShock versions.
type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		*s = flexString(str)
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(b, &num); err == nil {
		*s = flexString(num.String())
		return nil
	}
	return fmt.Errorf("expected string or number status")
}

func (c *RestClient) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &http.Client{Timeout: timeout}
}

func (c *RestClient) doGET(ctx context.Context, apiPath string, params url.Values, requireToken bool) ([]byte, error) {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("tshock rest base URL is empty")
	}
	if params == nil {
		params = url.Values{}
	}
	if requireToken {
		if strings.TrimSpace(c.Token) == "" {
			return nil, fmt.Errorf("tshock rest token missing for %s", apiPath)
		}
		params.Set("token", c.Token)
	}
	full := base + apiPath
	if enc := params.Encode(); enc != "" {
		full += "?" + enc
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if err != nil {
		return nil, fmt.Errorf("build tshock request %s: %w", apiPath, err)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		// Never return raw *url.Error because it embeds the full URL containing ?token=.
		if ue, ok := err.(*url.Error); ok {
			return nil, fmt.Errorf("tshock request %s failed: %v", apiPath, ue.Err)
		}
		return nil, fmt.Errorf("tshock request %s failed", apiPath)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read tshock response %s: %w", apiPath, err)
	}
	var env apiEnvelope
	_ = json.Unmarshal(body, &env)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if env.Error != "" {
			return nil, fmt.Errorf("tshock %s returned HTTP %d: %s", apiPath, resp.StatusCode, env.Error)
		}
		return nil, fmt.Errorf("tshock %s returned HTTP %d", apiPath, resp.StatusCode)
	}
	if env.Status != "" && env.Status != "200" {
		code, _ := strconv.Atoi(string(env.Status))
		if code >= 400 {
			if env.Error != "" {
				return nil, fmt.Errorf("tshock %s status %s: %s", apiPath, env.Status, env.Error)
			}
			return nil, fmt.Errorf("tshock %s status %s", apiPath, env.Status)
		}
	}
	return body, nil
}

func (c *RestClient) Status(ctx context.Context) (ServerStatus, error) {
	body, err := c.doGET(ctx, "/v2/server/status", nil, false)
	if err != nil {
		return ServerStatus{}, err
	}
	var st ServerStatus
	if err := json.Unmarshal(body, &st); err != nil {
		return ServerStatus{}, fmt.Errorf("decode tshock status: %w", err)
	}
	return st, nil
}

func (c *RestClient) RawCmd(ctx context.Context, cmd string) (string, error) {
	if strings.TrimSpace(cmd) == "" {
		return "", fmt.Errorf("tshock command is empty")
	}
	q := url.Values{"cmd": {cmd}}
	body, err := c.doGET(ctx, "/v3/server/rawcmd", q, true)
	if err != nil {
		return "", err
	}
	var env apiEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return "", fmt.Errorf("decode tshock rawcmd: %w", err)
	}
	if len(env.Response) == 0 {
		return "", nil
	}
	var lines []string
	if err := json.Unmarshal(env.Response, &lines); err == nil {
		return strings.Join(lines, "\n"), nil
	}
	var single string
	if err := json.Unmarshal(env.Response, &single); err == nil {
		return single, nil
	}
	return string(env.Response), nil
}

func (c *RestClient) Broadcast(ctx context.Context, msg string) (string, error) {
	q := url.Values{"msg": {msg}}
	body, err := c.doGET(ctx, "/v2/server/broadcast", q, true)
	if err != nil {
		return "", err
	}
	var env apiEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return "", nil
	}
	var single string
	if err := json.Unmarshal(env.Response, &single); err == nil {
		return single, nil
	}
	return "", nil
}

func (c *RestClient) PlayersList(ctx context.Context) ([]Player, error) {
	body, err := c.doGET(ctx, "/v2/players/list", nil, true)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Players []Player `json:"players"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode tshock players list: %w", err)
	}
	if payload.Players == nil {
		return []Player{}, nil
	}
	return payload.Players, nil
}

func (c *RestClient) SaveWorld(ctx context.Context) error {
	_, err := c.doGET(ctx, "/v2/world/save", nil, true)
	return err
}

func (c *RestClient) Shutdown(ctx context.Context, save bool) error {
	q := url.Values{
		"confirm": {"true"},
		"nosave":  {strconv.FormatBool(!save)},
	}
	_, err := c.doGET(ctx, "/v2/server/off", q, true)
	return err
}
