package resticcontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var (
	ErrBusy        = errors.New("已有 Restic 備份或維護工作正在執行")
	ErrUnavailable = errors.New("目前無法操作 Restic 備份服務")
	tailscaleIPv4  = netip.MustParsePrefix("100.64.0.0/10")
)

type Client struct {
	origin string
	token  string
	http   *http.Client
}

// NewClient uses server-side deployment settings. No admin request can change
// the destination, and redirects and environment proxies cannot carry the token.
func NewClient(origin, token string) (*Client, error) {
	endpoint, err := url.Parse(origin)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" ||
		(endpoint.EscapedPath() != "" && endpoint.EscapedPath() != "/") {
		return nil, errors.New("Restic 控制網址須為服務的來源網址")
	}
	addr, _ := netip.ParseAddr(endpoint.Hostname())
	private := addr.IsLoopback() || addr.IsPrivate() || tailscaleIPv4.Contains(addr)
	if endpoint.Scheme != "https" && !(endpoint.Scheme == "http" && private) {
		return nil, errors.New("Restic 控制網址須使用 HTTPS 或私有 IP")
	}
	if !ValidToken(token) {
		return nil, errors.New("Restic 控制金鑰格式錯誤")
	}
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout: 3 * time.Second,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConnsPerHost: 2,
	}
	return &Client{
		origin: strings.TrimRight(endpoint.String(), "/"),
		token:  token,
		http: &http.Client{
			Transport: transport,
			Timeout:   6 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var result Status
	err := c.request(ctx, http.MethodGet, StatusPath, nil, http.StatusOK, &result)
	return result, err
}

func (c *Client) SaveSchedule(ctx context.Context, schedule Schedule) (Status, error) {
	var result Status
	err := c.request(ctx, http.MethodPut, SchedulePath, schedule, http.StatusOK, &result)
	return result, err
}

func (c *Client) Start(ctx context.Context) (Run, error) {
	var run Run
	err := c.request(ctx, http.MethodPost, RunPath, struct{}{}, http.StatusAccepted, &run)
	return run, err
}

func (c *Client) request(ctx context.Context, method, path string, body any, expected int, result any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.origin+path, reader)
	if err != nil {
		return ErrUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict {
		return ErrBusy
	}
	if response.StatusCode != expected {
		return ErrUnavailable
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(result); err != nil {
		return ErrUnavailable
	}
	return nil
}
