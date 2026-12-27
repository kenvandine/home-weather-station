package gateway

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/kenvandine/home-weather-station/internal/metrics"
)

// Units are the display units chosen on the gateway. They matter for parsing
// when a value arrives without its own unit.
type Units struct {
	Temp     string `json:"temp"`     // C, F
	Pressure string `json:"pressure"` // hPa, inHg, mmHg
	Wind     string `json:"wind"`     // m/s, km/h, mph, knots, ft/s, BFT
	Rain     string `json:"rain"`     // mm, in
	Light    string `json:"light"`    // Klux, W/m2, Kfc
}

// DefaultUnits are what a factory-fresh gateway uses.
var DefaultUnits = Units{Temp: "C", Pressure: "hPa", Wind: "m/s", Rain: "mm", Light: "W/m2"}

func pick(list []string, code, def string) string {
	i, err := strconv.Atoi(strings.TrimSpace(code))
	if err != nil || i < 0 || i >= len(list) {
		return def
	}
	return list[i]
}

// ParseUnits decodes a get_units_info response.
func ParseUnits(m map[string]any) Units {
	d := DefaultUnits
	return Units{
		Temp:     pick([]string{"C", "F"}, text(m["temperature"]), d.Temp),
		Pressure: pick([]string{"hPa", "inHg", "mmHg"}, text(m["pressure"]), d.Pressure),
		Wind:     pick([]string{"m/s", "km/h", "mph", "knots", "ft/s", "BFT"}, text(m["wind"]), d.Wind),
		Rain:     pick([]string{"mm", "in"}, text(m["rain"]), d.Rain),
		Light:    pick([]string{"Klux", "W/m2", "Kfc"}, text(m["light"]), d.Light),
	}
}

var number = regexp.MustCompile(`^\s*([-+]?\d+(?:\.\d+)?)\s*(.*?)\s*$`)

// split separates "5.4 mph" into its number and unit. Placeholders the
// gateway uses for missing data, such as "--.-", return ok=false.
func split(s string) (v float64, unit string, ok bool) {
	p := number.FindStringSubmatch(s)
	if p == nil {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(p[1], 64)
	return v, p[2], err == nil
}

// luxPerWatt is the lux to W/m² factor Ecowitt itself uses for sunlight.
const luxPerWatt = 126.7

// beaufort holds the lowest speed of each force, in m/s.
var beaufort = []float64{0, 0.5, 1.6, 3.4, 5.5, 8, 10.8, 13.9, 17.2, 20.8, 24.5, 28.5, 32.7}

// canonical converts v to the storage unit of kind. An empty or unknown unit
// falls back to the gateway's setting.
func canonical(kind metrics.Kind, v float64, unit string, u Units) float64 {
	if out, ok := convert(kind, v, unit); ok {
		return out
	}
	def := ""
	switch kind {
	case metrics.Temp:
		def = u.Temp
	case metrics.Pressure:
		def = u.Pressure
	case metrics.VPD:
		def = u.Pressure
		if def == "hPa" {
			def = "kPa"
		}
	case metrics.Speed:
		def = u.Wind
	case metrics.Rain, metrics.RainRate:
		def = u.Rain
	case metrics.Irradiance:
		def = u.Light
	case metrics.Distance:
		def = "km"
		if u.Wind == "mph" {
			def = "mi"
		} else if u.Wind == "knots" {
			def = "nmi"
		}
	}
	if out, ok := convert(kind, v, def); ok {
		return out
	}
	return v
}

func convert(kind metrics.Kind, v float64, unit string) (float64, bool) {
	n := strings.ToLower(strings.TrimSpace(unit))
	switch kind {
	case metrics.Temp:
		switch strings.TrimPrefix(n, "°") {
		case "c", "℃":
			return v, true
		case "f", "℉":
			return (v - 32) / 1.8, true
		}
	case metrics.Pressure:
		switch n {
		case "hpa", "mbar":
			return v, true
		case "kpa":
			return v * 10, true
		case "inhg":
			return v * 33.86389, true
		case "mmhg":
			return v * 1.333224, true
		}
	case metrics.VPD:
		switch n {
		case "kpa":
			return v, true
		case "hpa":
			return v / 10, true
		case "inhg":
			return v * 3.386389, true
		case "mmhg":
			return v * 0.1333224, true
		}
	case metrics.Speed:
		switch n {
		case "m/s":
			return v, true
		case "km/h", "kph":
			return v / 3.6, true
		case "mph":
			return v * 0.44704, true
		case "knots", "knot", "kn", "kts":
			return v * 0.514444, true
		case "ft/s", "fps":
			return v * 0.3048, true
		case "bft":
			i := int(v)
			if i < 0 || i >= len(beaufort) {
				return 0, false
			}
			return beaufort[i], true
		}
	case metrics.Rain, metrics.RainRate:
		n = strings.TrimSuffix(strings.TrimSuffix(strings.ReplaceAll(n, " ", ""), "/hr"), "/h")
		switch n {
		case "mm":
			return v, true
		case "in", "inch":
			return v * 25.4, true
		}
	case metrics.Irradiance:
		switch strings.ReplaceAll(n, "²", "2") {
		case "w/m2":
			return v, true
		case "klux":
			return v * 1000 / luxPerWatt, true
		case "kfc":
			return v * 10763.91 / luxPerWatt, true
		}
	case metrics.Distance:
		switch n {
		case "km":
			return v, true
		case "mi", "mile", "miles":
			return v * 1.609344, true
		case "nmi":
			return v * 1.852, true
		}
	case metrics.Depth:
		switch n {
		case "mm":
			return v, true
		case "cm":
			return v * 10, true
		case "in", "inch":
			return v * 25.4, true
		case "ft":
			return v * 304.8, true
		}
	default:
		return v, true
	}
	return 0, false
}
