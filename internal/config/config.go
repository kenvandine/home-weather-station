// Package config loads settings from a JSON file, with environment overrides.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config is everything the service can be told.
type Config struct {
	// Gateway is the address of the Ecowitt gateway on the local network.
	Gateway string `json:"gateway"`
	// GatewayPassword is needed only if its local web page asks for one.
	GatewayPassword string `json:"gateway-password"`
	Listen          string `json:"listen"`
	Port            int    `json:"port"`
	StationName     string `json:"station-name"`
	// PollInterval is how often the gateway is asked for live data, in seconds.
	PollInterval int `json:"poll-interval"`
	// RecordInterval is how often readings are saved, in seconds.
	RecordInterval int `json:"record-interval"`
	// RawDays is how long the saved readings stay at full detail. Hourly
	// summaries are kept forever.
	RawDays int `json:"raw-days"`
	// ImportSD fills gaps in history from the gateway's SD card.
	ImportSD bool `json:"import-sd"`
	// Timezone is an IANA name; empty means use the gateway's.
	Timezone string `json:"timezone"`
	DataDir  string `json:"-"`
}

// Default returns the settings used when nothing is configured.
func Default() Config {
	return Config{Port: 8099, StationName: "Home weather", PollInterval: 15, RecordInterval: 60, RawDays: 90, ImportSD: true}
}

// Keys lists the setting names, which are also the snap option names.
var Keys = []string{"gateway", "gateway-password", "listen", "port", "station-name",
	"poll-interval", "record-interval", "raw-days", "import-sd", "timezone"}

// Set assigns a setting from text. Empty text leaves the default alone.
func (c *Config) Set(key, val string) error {
	val = strings.TrimSpace(val)
	if val == "" {
		return nil
	}
	num := func(p *int) error {
		n, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("%s must be a whole number, not %q", key, val)
		}
		*p = n
		return nil
	}
	switch key {
	case "gateway":
		c.Gateway = strings.TrimSuffix(strings.TrimPrefix(val, "http://"), "/")
	case "gateway-password":
		c.GatewayPassword = val
	case "listen":
		c.Listen = val
	case "port":
		return num(&c.Port)
	case "station-name":
		c.StationName = val
	case "poll-interval":
		return num(&c.PollInterval)
	case "record-interval":
		return num(&c.RecordInterval)
	case "raw-days":
		return num(&c.RawDays)
	case "import-sd":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("import-sd must be true or false, not %q", val)
		}
		c.ImportSD = b
	case "timezone":
		c.Timezone = val
	default:
		return fmt.Errorf("unknown setting %q", key)
	}
	return nil
}

var hostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

func validHost(s string) bool {
	h := s
	if host, port, err := net.SplitHostPort(s); err == nil {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return false
		}
		h = host
	}
	return net.ParseIP(strings.Trim(h, "[]")) != nil || hostname.MatchString(h)
}

// Validate explains the first problem found.
func (c Config) Validate() error {
	if c.Gateway != "" && !validHost(c.Gateway) {
		return fmt.Errorf("gateway must be an IP address or host name, not %q", c.Gateway)
	}
	if c.Listen != "" && net.ParseIP(c.Listen) == nil {
		return fmt.Errorf("listen must be an IP address, not %q", c.Listen)
	}
	for _, r := range []struct {
		name      string
		v, lo, hi int
	}{
		{"port", c.Port, 1, 65535},
		{"poll-interval", c.PollInterval, 5, 3600},
		{"record-interval", c.RecordInterval, 30, 3600},
		{"raw-days", c.RawDays, 2, 36500},
	} {
		if r.v < r.lo || r.v > r.hi {
			return fmt.Errorf("%s must be between %d and %d, not %d", r.name, r.lo, r.hi, r.v)
		}
	}
	if c.Timezone != "" {
		if _, err := time.LoadLocation(c.Timezone); err != nil {
			return fmt.Errorf("timezone %q is not an IANA name such as America/New_York", c.Timezone)
		}
	}
	return nil
}

// Load reads path if it exists, then applies HWS_* environment variables, such
// as HWS_GATEWAY or HWS_RECORD_INTERVAL.
func Load(path string) (Config, error) {
	c := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return c, err
		default:
			if err := json.Unmarshal(b, &c); err != nil {
				return c, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	for _, k := range Keys {
		if err := c.Set(k, os.Getenv("HWS_"+strings.ToUpper(strings.ReplaceAll(k, "-", "_")))); err != nil {
			return c, err
		}
	}
	return c, c.Validate()
}

// Save writes c for Load to read. The file may hold a password, so only the
// owner can read it.
func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
