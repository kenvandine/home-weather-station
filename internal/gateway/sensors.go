package gateway

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Sensor is one slot in the gateway's sensor list.
type Sensor struct {
	Type       int    `json:"type"`
	Model      string `json:"model"`
	Name       string `json:"name"`
	ID         string `json:"id"`
	Registered bool   `json:"registered"`
	Enabled    bool   `json:"enabled"`
	Battery    *int   `json:"battery"`
	// BatteryState is ok, low, external or unknown.
	BatteryState string `json:"batteryState"`
	// BatteryBars says whether Battery is a 0 to 5 level worth drawing.
	BatteryBars bool   `json:"batteryBars"`
	Signal      *int   `json:"signal"`
	RSSI        *int   `json:"rssi"`
	Firmware    string `json:"firmware,omitempty"`
}

// flagBattery lists the models that report battery as 0 = fine, 1 = low.
var flagBattery = map[string]bool{"wh25": true, "wh26": true, "wh31": true, "wh65": true, "wh69": true}

func integer(v any) *int {
	n, err := strconv.Atoi(strings.TrimSpace(text(v)))
	if err != nil {
		return nil
	}
	return &n
}

// ParseSensors decodes the rows of get_sensors_info.
func ParseSensors(list []map[string]any) []Sensor {
	seen := map[string]bool{}
	var out []Sensor
	for _, r := range list {
		s := Sensor{
			Model: strings.ToLower(text(r["img"])), Name: text(r["name"]), ID: strings.ToUpper(text(r["id"])),
			Enabled: text(r["idst"]) != "0", Battery: integer(r["batt"]), Signal: integer(r["signal"]),
			RSSI: integer(r["rssi"]), Firmware: text(r["version"]), Type: -1,
		}
		if t := integer(r["type"]); t != nil {
			s.Type = *t
		}
		k := fmt.Sprint(s.Type, "/", s.Name)
		if seen[k] { // some firmware repeats the last page
			continue
		}
		seen[k] = true
		switch s.ID {
		case "FFFFFFFE":
			s.Enabled = false
		case "FFFFFFFF", "":
		default:
			s.Registered = true
		}
		s.BatteryState = "unknown"
		if s.Registered && s.Battery != nil {
			switch b := *s.Battery; {
			case b == 6:
				s.BatteryState = "external"
			case b < 0 || b > 6:
			case flagBattery[s.Model] && b <= 1:
				s.BatteryState = map[int]string{0: "ok", 1: "low"}[b]
			case b <= 1:
				s.BatteryState, s.BatteryBars = "low", true
			default:
				s.BatteryState, s.BatteryBars = "ok", true
			}
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

var secret = regexp.MustCompile(`(?i)(pwd|passw|_key$|^key$|secret|token)`)

// Redact blanks credentials anywhere in a gateway response. The gateway hands
// out its Wi-Fi password and upload keys to anyone who asks; we do not.
func Redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			if secret.MatchString(k) {
				if text(e) == "" {
					out[k] = ""
				} else {
					out[k] = "hidden"
				}
				continue
			}
			out[k] = Redact(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = Redact(e)
		}
		return out
	}
	return v
}
