package gateway

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kenvandine/home-weather-station/internal/metrics"
)

// Live is one decoded get_livedata_info response.
type Live struct {
	// Values holds every understood reading in canonical units.
	Values map[string]float64
	// Names holds the names given to channel sensors, keyed like th.ch1.
	Names map[string]string
	// LastStrike is the gateway's own text for the last lightning strike.
	LastStrike string
	// Unknown holds readings this version does not understand, as sent.
	Unknown []Unknown
}

// Unknown is a reading passed through untouched.
type Unknown struct {
	Block string `json:"block"`
	ID    string `json:"id"`
	Value string `json:"value"`
}

// text renders any JSON scalar the way the gateway would have written it.
func text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

var commonIDs = map[string]string{
	"0x01": "temp.indoor", "0x02": "temp.outdoor", "0x03": "dewpoint", "0x04": "windchill",
	"0x05": "heat_index", "0x06": "humidity.indoor", "0x07": "humidity.outdoor",
	"0x08": "pressure.abs", "0x09": "pressure.rel", "0x0A": "wind.dir", "0x0B": "wind.speed",
	"0x0C": "wind.gust", "0x15": "solar", "0x16": "uv.radiation", "0x17": "uv.index",
	"0x19": "wind.day_max", "0x6D": "wind.dir_avg", "0xA1": "bgt", "0xA2": "wbgt",
	// Plain decimal IDs are separate from the hex ones: "3" is not "0x03".
	"3": "feels_like", "4": "apparent", "5": "vpd",
}

var rainIDs = map[string]string{
	"0x0D": "event", "0x0E": "rate", "0x10": "day", "0x11": "week", "0x12": "month",
	"0x13": "year", "0x14": "total", "0x7C": "24h", "0x7D": "hour",
	"srain": "raining", "srain_piezo": "raining",
}

var airFields = map[string]string{
	"temp": "air.temp", "humidity": "air.humidity", "CO2": "air.co2", "CO2_24H": "air.co2_24h",
	"PM1": "air.pm1", "PM1_24H": "air.pm1_24h", "PM1_RealAQI": "air.pm1_aqi", "PM1_24HAQI": "air.pm1_aqi_24h",
	"PM25": "air.pm25", "PM25_24H": "air.pm25_24h", "PM25_RealAQI": "air.pm25_aqi", "PM25_24HAQI": "air.pm25_aqi_24h",
	"PM4": "air.pm4", "PM4_24H": "air.pm4_24h", "PM4_RealAQI": "air.pm4_aqi", "PM4_24HAQI": "air.pm4_aqi_24h",
	"PM10": "air.pm10", "PM10_24H": "air.pm10_24h", "PM10_RealAQI": "air.pm10_aqi", "PM10_24HAQI": "air.pm10_aqi_24h",
}

type channelBlock struct {
	family string
	fields map[string]string
}

var channelBlocks = map[string]channelBlock{
	"ch_aisle": {"th", map[string]string{"temp": "temp", "humidity": "humidity"}},
	"ch_temp":  {"probe", map[string]string{"temp": "temp"}},
	"ch_soil":  {"soil", map[string]string{"humidity": "moisture"}},
	"ch_ec":    {"soil", map[string]string{"humidity": "moisture", "temp": "temp", "ec": "ec"}},
	"ch_leaf":  {"leaf", map[string]string{"humidity": "wetness"}},
	"ch_leak":  {"leak", map[string]string{"status": "status"}},
	"ch_pm25": {"pm25", map[string]string{"PM25": "now", "PM25_24H": "avg_24h",
		"PM25_RealAQI": "aqi", "PM25_24HAQI": "aqi_24h"}},
	"ch_lds": {"depth", map[string]string{"air": "air", "depth": "depth", "total_heat": "heater"}},
}

// ignoredFields accompany readings but are not readings: names, units, and
// battery state, which get_sensors_info reports more consistently.
var ignoredFields = map[string]bool{"channel": true, "name": true, "unit": true, "battery": true,
	"voltage": true, "timestamp": true, "date": true, "total_height": true, "level": true}

// ParseLive decodes a get_livedata_info response.
func ParseLive(raw map[string]any, u Units) Live {
	l := Live{Values: map[string]float64{}, Names: map[string]string{}}

	// put stores s under key. missing readings ("--.-") are dropped quietly.
	put := func(key, s, unit string) {
		m, ok := metrics.Lookup(key)
		if !ok {
			return
		}
		if m.Kind == metrics.Bool {
			if v, ok := boolean(s); ok {
				l.Values[key] = v
			}
			return
		}
		v, own, ok := split(s)
		if !ok {
			return
		}
		if own == "" {
			own = unit
		}
		l.Values[key] = canonical(m.Kind, v, own, u)
	}
	unknown := func(block, id string, v any) {
		if s := text(v); s != "" {
			l.Unknown = append(l.Unknown, Unknown{block, id, s})
		}
	}

	for block, v := range raw {
		for _, item := range rows(v) {
			unit := text(item["unit"])
			switch block {
			case "common_list":
				id := text(item["id"])
				if key, ok := commonIDs[id]; ok {
					put(key, text(item["val"]), unit)
				} else {
					unknown(block, id, item["val"])
				}
			case "rain", "piezoRain":
				prefix := map[string]string{"rain": "rain.", "piezoRain": "piezo."}[block]
				id := text(item["id"])
				if name, ok := rainIDs[id]; ok {
					put(prefix+name, text(item["val"]), unit)
				} else {
					unknown(block, id, item["val"])
				}
			case "wh25":
				put("temp.indoor", text(item["intemp"]), unit)
				put("humidity.indoor", text(item["inhumi"]), "")
				put("pressure.abs", text(item["abs"]), "")
				put("pressure.rel", text(item["rel"]), "")
				put("co2.indoor", text(item["CO2"]), "")
				put("co2.indoor_24h", text(item["CO2_24H"]), "")
			case "lightning":
				put("lightning.distance", text(item["distance"]), "")
				put("lightning.count", text(item["count"]), "")
				if l.LastStrike = text(item["date"]); l.LastStrike == "" {
					l.LastStrike = text(item["timestamp"])
				}
				if strings.HasPrefix(l.LastStrike, "-") {
					l.LastStrike = ""
				}
			case "co2":
				for f, val := range item {
					if key, ok := airFields[f]; ok {
						put(key, text(val), map[bool]string{true: unit}[f == "temp"])
					} else if !ignoredFields[f] {
						unknown(block, f, val)
					}
				}
			case "console":
				put("console.battery_volt", text(item["console_batt_volt"]), "")
				put("console.external_volt", text(item["console_ext_volt"]), "")
			case "debug":
				// Heap and uptime; shown from the raw response instead.
			default:
				cb, ok := channelBlocks[block]
				ch, err := strconv.Atoi(text(item["channel"]))
				if !ok || err != nil {
					for f, val := range item {
						unknown(block, f, val)
					}
					continue
				}
				id := fmt.Sprintf("%s.ch%d", cb.family, ch)
				if n := strings.TrimSpace(text(item["name"])); n != "" {
					l.Names[id] = n
				}
				for f, val := range item {
					if what, ok := cb.fields[f]; ok {
						// "unit" on a channel row covers temperature and depth only.
						put(id+"."+what, text(val), unit)
					} else if !ignoredFields[f] {
						unknown(block, id+"."+f, val)
					}
				}
			}
		}
	}
	return l
}

// boolean reads the ways gateways spell yes and no, including leak states.
func boolean(s string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "0", "normal", "no", "false", "no rain":
		return 0, true
	case "1", "leaking", "leak", "yes", "true", "raining":
		return 1, true
	}
	return 0, false
}

// rows treats v as a list of objects; a lone object counts as a list of one.
func rows(v any) []map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return []map[string]any{t}
	case []any:
		var out []map[string]any
		for _, e := range t {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}
