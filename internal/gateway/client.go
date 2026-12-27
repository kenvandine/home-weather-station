// Package gateway talks to an Ecowitt gateway (GW3000 and relatives) over its
// local HTTP API and turns what it says into canonical readings.
package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client reads one gateway. It never changes a setting on the device.
type Client struct {
	base     string
	files    string
	password string
	http     *http.Client

	// The gateway is a small microcontroller: ask it one thing at a time.
	mu       sync.Mutex
	loggedIn bool
}

// New returns a client for host, which may carry a port.
func New(host, password string) *Client {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	return &Client{
		base:     "http://" + host,
		files:    "http://" + net.JoinHostPort(strings.Trim(name, "[]"), "81"),
		password: password,
		http:     &http.Client{Timeout: 15 * time.Second},
	}
}

// SetFilesURL overrides where SD card files are served, for tests.
func (c *Client) SetFilesURL(u string) { c.files = u }

func (c *Client) login(ctx context.Context) error {
	if c.password == "" || c.loggedIn {
		return nil
	}
	form := url.Values{"pwd": {base64.StdEncoding.EncodeToString([]byte(c.password))}}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+"/set_login_info", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("gateway refused the password (HTTP %d)", resp.StatusCode)
	}
	c.loggedIn = true
	return nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.login(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/"+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.loggedIn = false
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		c.loggedIn = false
		return fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	if err := json.Unmarshal(bytes.ToValidUTF8(body, nil), out); err != nil {
		c.loggedIn = false // a login page instead of JSON ends up here
		return fmt.Errorf("%s: not the JSON expected from an Ecowitt gateway: %w", path, err)
	}
	return nil
}

// Object fetches an endpoint that answers with a JSON object.
func (c *Client) Object(ctx context.Context, path string) (map[string]any, error) {
	var m map[string]any
	err := c.get(ctx, path, &m)
	return m, err
}

// Any fetches an endpoint whose answer may be an object or a list.
func (c *Client) Any(ctx context.Context, path string) (any, error) {
	var v any
	err := c.get(ctx, path, &v)
	return v, err
}

// Units fetches the display units set on the gateway.
func (c *Client) Units(ctx context.Context) (Units, error) {
	m, err := c.Object(ctx, "get_units_info")
	if err != nil {
		return DefaultUnits, err
	}
	return ParseUnits(m), nil
}

// Live fetches current readings, along with the raw response.
func (c *Client) Live(ctx context.Context, u Units) (Live, map[string]any, error) {
	m, err := c.Object(ctx, "get_livedata_info")
	if err != nil {
		return Live{}, nil, err
	}
	return ParseLive(m, u), m, nil
}

// Sensors fetches every page of the sensor list.
func (c *Client) Sensors(ctx context.Context) ([]Sensor, error) {
	var all []map[string]any
	for page := 1; page <= 5; page++ {
		v, err := c.Any(ctx, fmt.Sprintf("get_sensors_info?page=%d", page))
		if err != nil {
			if page > 2 { // older firmware has two pages and dislikes a third
				break
			}
			return nil, err
		}
		r := rows(v)
		if len(r) == 0 {
			break
		}
		all = append(all, r...)
	}
	return ParseSensors(all), nil
}

// File opens a history file from the SD card, which has its own port.
func (c *Client) File(ctx context.Context, name string) (io.ReadCloser, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, "GET", c.files+"/"+url.PathEscape(name), nil)
	if err != nil {
		return nil, err
	}
	// Month files run to megabytes on a slow device; the caller's context bounds it.
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", name, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
