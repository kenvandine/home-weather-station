// Package metrics is the catalog of everything a gateway can report: stable
// keys, human labels, how values are measured and how they aggregate.
//
// Values are stored in canonical metric units (see Kind); the web UI converts
// them for display.
package metrics

import (
	"fmt"
	"regexp"
	"strings"
)

// Kind says what a number measures, and so which canonical unit it is in.
type Kind string

const (
	Temp       Kind = "temp"       // °C
	Percent    Kind = "percent"    // %
	Pressure   Kind = "pressure"   // hPa
	VPD        Kind = "vpd"        // kPa
	Speed      Kind = "speed"      // m/s
	Direction  Kind = "direction"  // degrees
	Rain       Kind = "rain"       // mm
	RainRate   Kind = "rainrate"   // mm/h
	Irradiance Kind = "irradiance" // W/m²
	UVRad      Kind = "uvrad"      // µW/m²
	Index      Kind = "index"
	Distance   Kind = "distance" // km
	Depth      Kind = "depth"    // mm
	Count      Kind = "count"
	PPM        Kind = "ppm"
	PM         Kind = "pm" // µg/m³
	AQI        Kind = "aqi"
	EC         Kind = "ec" // µS/cm
	Bool       Kind = "bool"
	Volt       Kind = "volt"
	Level      Kind = "level" // battery or signal bars
)

// Agg says how samples combine into a longer bucket.
type Agg string

const (
	// Mean charts the average with a min/max band.
	Mean Agg = "mean"
	// Max charts the peak, for gusts and running totals.
	Max Agg = "max"
	// Vector is a circular mean, for wind direction.
	Vector Agg = "vector"
	// Sum charts increments of the running counter named by Meta.Source.
	Sum Agg = "sum"
)

// Meta describes one metric.
type Meta struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Group string `json:"group"`
	Kind  Kind   `json:"kind"`
	Agg   Agg    `json:"agg"`
	// Source is the stored counter a Sum metric is derived from.
	Source string `json:"source,omitempty"`
	// Tolerance is how far a counter may fall without that being a reset.
	Tolerance float64 `json:"-"`
}

var fixed = map[string]Meta{}
var order []string

func add(key, label, group string, kind Kind, agg Agg) {
	fixed[key] = Meta{Key: key, Label: label, Group: group, Kind: kind, Agg: agg}
	order = append(order, key)
}

func init() {
	add("temp.outdoor", "Temperature", "Outdoor", Temp, Mean)
	add("feels_like", "Feels like", "Outdoor", Temp, Mean)
	add("apparent", "Apparent temperature", "Outdoor", Temp, Mean)
	add("dewpoint", "Dew point", "Outdoor", Temp, Mean)
	add("windchill", "Wind chill", "Outdoor", Temp, Mean)
	add("heat_index", "Heat index", "Outdoor", Temp, Mean)
	add("humidity.outdoor", "Humidity", "Outdoor", Percent, Mean)
	add("vpd", "Vapor pressure deficit", "Outdoor", VPD, Mean)
	add("bgt", "Black globe temperature", "Outdoor", Temp, Mean)
	add("wbgt", "Wet bulb globe temperature", "Outdoor", Temp, Mean)

	add("temp.indoor", "Indoor temperature", "Indoor", Temp, Mean)
	add("humidity.indoor", "Indoor humidity", "Indoor", Percent, Mean)
	add("co2.indoor", "Indoor CO₂", "Indoor", PPM, Mean)
	add("co2.indoor_24h", "Indoor CO₂, 24-hour average", "Indoor", PPM, Mean)

	add("pressure.rel", "Pressure (relative)", "Pressure", Pressure, Mean)
	add("pressure.abs", "Pressure (absolute)", "Pressure", Pressure, Mean)

	add("wind.speed", "Wind speed", "Wind", Speed, Mean)
	add("wind.gust", "Wind gust", "Wind", Speed, Max)
	add("wind.day_max", "Strongest gust today", "Wind", Speed, Max)
	add("wind.dir", "Wind direction", "Wind", Direction, Vector)
	add("wind.dir_avg", "Wind direction, 10-minute average", "Wind", Direction, Vector)

	add("solar", "Solar radiation", "Sun", Irradiance, Mean)
	add("uv.index", "UV index", "Sun", Index, Mean)
	add("uv.radiation", "UV radiation", "Sun", UVRad, Mean)

	for _, g := range []struct{ p, name, group string }{
		{"rain", "Rain", "Rain"}, {"piezo", "Rain", "Rain (piezo gauge)"},
	} {
		add(g.p+".amount", "Rainfall", g.group, Rain, Sum)
		m := fixed[g.p+".amount"]
		m.Source, m.Tolerance = g.p+".year", 0.6
		fixed[g.p+".amount"] = m
		add(g.p+".rate", "Rain rate", g.group, RainRate, Max)
		add(g.p+".event", "Rain this event", g.group, Rain, Max)
		add(g.p+".hour", "Rain this hour", g.group, Rain, Max)
		add(g.p+".day", "Rain today", g.group, Rain, Max)
		add(g.p+".24h", "Rain, last 24 hours", g.group, Rain, Max)
		add(g.p+".week", "Rain this week", g.group, Rain, Max)
		add(g.p+".month", "Rain this month", g.group, Rain, Max)
		add(g.p+".year", "Rain this year", g.group, Rain, Max)
		add(g.p+".total", "Rain, all time", g.group, Rain, Max)
		add(g.p+".raining", "Raining now", g.group, Bool, Max)
	}

	add("lightning.strikes", "Lightning strikes", "Lightning", Count, Sum)
	m := fixed["lightning.strikes"]
	m.Source = "lightning.count"
	fixed["lightning.strikes"] = m
	add("lightning.count", "Strikes today", "Lightning", Count, Max)
	add("lightning.distance", "Last strike distance", "Lightning", Distance, Mean)

	add("air.co2", "CO₂", "Air quality", PPM, Mean)
	add("air.co2_24h", "CO₂, 24-hour average", "Air quality", PPM, Mean)
	for _, p := range []struct{ k, l string }{{"pm1", "PM1.0"}, {"pm25", "PM2.5"}, {"pm4", "PM4.0"}, {"pm10", "PM10"}} {
		add("air."+p.k, p.l, "Air quality", PM, Mean)
		add("air."+p.k+"_24h", p.l+", 24-hour average", "Air quality", PM, Mean)
		add("air."+p.k+"_aqi", p.l+" AQI", "Air quality", AQI, Mean)
		add("air."+p.k+"_aqi_24h", p.l+" AQI, 24-hour", "Air quality", AQI, Mean)
	}
	add("air.temp", "Air sensor temperature", "Air quality", Temp, Mean)
	add("air.humidity", "Air sensor humidity", "Air quality", Percent, Mean)

	add("console.battery_volt", "Console battery", "Gateway", Volt, Mean)
	add("console.external_volt", "Console external supply", "Gateway", Volt, Mean)
}

type channel struct {
	label string
	group string
	kind  Kind
	agg   Agg
}

// channels describes the per-channel sensors; %d is the channel number.
var channels = map[string]channel{
	"th.temp":       {"Channel %d temperature", "Temperature & humidity", Temp, Mean},
	"th.humidity":   {"Channel %d humidity", "Temperature & humidity", Percent, Mean},
	"probe.temp":    {"Probe %d temperature", "Temperature probes", Temp, Mean},
	"soil.moisture": {"Soil %d moisture", "Soil", Percent, Mean},
	"soil.temp":     {"Soil %d temperature", "Soil", Temp, Mean},
	"soil.ec":       {"Soil %d conductivity", "Soil", EC, Mean},
	"soil.ad":       {"Soil %d raw reading", "Soil", Count, Mean},
	"leaf.wetness":  {"Leaf %d wetness", "Leaf wetness", Percent, Mean},
	"leak.status":   {"Leak sensor %d", "Water leak", Bool, Max},
	"pm25.now":      {"PM2.5 channel %d", "Air quality", PM, Mean},
	"pm25.avg_24h":  {"PM2.5 channel %d, 24-hour average", "Air quality", PM, Mean},
	"pm25.aqi":      {"PM2.5 AQI channel %d", "Air quality", AQI, Mean},
	"pm25.aqi_24h":  {"PM2.5 AQI channel %d, 24-hour", "Air quality", AQI, Mean},
	"depth.air":     {"Level %d air gap", "Liquid level", Depth, Mean},
	"depth.depth":   {"Level %d depth", "Liquid level", Depth, Mean},
	"depth.heater":  {"Level %d heater count", "Liquid level", Count, Max},
}

var channelKey = regexp.MustCompile(`^([a-z0-9]+)\.ch(\d+)\.([a-z0-9_]+)$`)
var sensorKey = regexp.MustCompile(`^sensor\.([0-9a-z]+)\.(battery|signal)$`)

// ChannelKey builds the key for a per-channel reading, such as th.ch2.temp.
func ChannelKey(family string, ch int, what string) string {
	return fmt.Sprintf("%s.ch%d.%s", family, ch, what)
}

// Lookup returns the description of key, and whether the key is known.
func Lookup(key string) (Meta, bool) {
	if m, ok := fixed[key]; ok {
		return m, true
	}
	if p := channelKey.FindStringSubmatch(key); p != nil {
		if c, ok := channels[p[1]+"."+p[3]]; ok {
			var n int
			fmt.Sscan(p[2], &n)
			return Meta{Key: key, Label: fmt.Sprintf(c.label, n), Group: c.group, Kind: c.kind, Agg: c.agg}, true
		}
	}
	if p := sensorKey.FindStringSubmatch(key); p != nil {
		return Meta{Key: key, Label: "Sensor " + strings.ToUpper(p[1]) + " " + p[2],
			Group: "Sensor health", Kind: Level, Agg: Mean}, true
	}
	return Meta{}, false
}

// Derived lists the metrics computed from stored counters at query time.
func Derived() []Meta {
	var out []Meta
	for _, k := range order {
		if fixed[k].Source != "" {
			out = append(out, fixed[k])
		}
	}
	return out
}

// Rank orders keys for display: catalog order first, then channels by name.
func Rank(key string) int {
	for i, k := range order {
		if k == key {
			return i
		}
	}
	if strings.HasPrefix(key, "sensor.") {
		return len(order) + 1
	}
	return len(order)
}
