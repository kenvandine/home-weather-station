package gateway

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kenvandine/home-weather-station/internal/metrics"
)

// Card is the SD card in a gateway.
type Card struct {
	Info map[string]any `json:"info"`
	// Interval is how often the gateway logs a row.
	Interval time.Duration `json:"-"`
	Files    []CardFile    `json:"files"`
}

// CardFile is one history file.
type CardFile struct {
	Name string `json:"name"`
	Size string `json:"size"`
	// Month is the first of the month the file covers, zero if not a data file.
	Month time.Time `json:"-"`
}

var dataFile = regexp.MustCompile(`^(\d{4})(\d{2})(.*)\.csv$`)

// ParseCard decodes get_sdmmc_info.
func ParseCard(m map[string]any) Card {
	c := Card{Interval: 5 * time.Minute, Files: []CardFile{}}
	c.Info, _ = m["info"].(map[string]any)
	if n := integer(c.Info["Interval"]); n != nil && *n > 0 {
		c.Interval = time.Duration(*n) * time.Minute
	}
	for _, r := range rows(m["file_list"]) {
		if t := text(r["type"]); t != "file" && t != "1" {
			continue
		}
		f := CardFile{Name: text(r["name"]), Size: text(r["size"])}
		if p := dataFile.FindStringSubmatch(f.Name); p != nil {
			f.Month, _ = time.Parse("200601", p[1]+p[2])
		}
		c.Files = append(c.Files, f)
	}
	return c
}

// Point is one reading at one time.
type Point struct {
	T int64
	V float64
}

var csvColumns = map[string]string{
	"indoor temperature": "temp.indoor", "indoor humidity": "humidity.indoor",
	"abs pressure": "pressure.abs", "rel pressure": "pressure.rel",
	"feels like": "feels_like", "outdoor temperature": "temp.outdoor", "outdoor humidity": "humidity.outdoor",
	"dew point": "dewpoint", "vpd": "vpd", "wind": "wind.speed", "gust": "wind.gust",
	"wind direction": "wind.dir", "solar rad": "solar", "uv-index": "uv.index", "bgt": "bgt", "wbgt": "wbgt",
	"rain rate": "rain.rate", "hourly rain": "rain.hour", "event rain": "rain.event", "daily rain": "rain.day",
	"24h rain": "rain.24h", "weekly rain": "rain.week", "monthly rain": "rain.month",
	"yearly rain": "rain.year", "total rain": "rain.total",
	"piezo rate": "piezo.rate", "piezo hourly rain": "piezo.hour", "piezo event rain": "piezo.event",
	"piezo daily rain": "piezo.day", "piezo 24h rain": "piezo.24h", "piezo weekly rain": "piezo.week",
	"piezo monthly rain": "piezo.month", "piezo yearly rain": "piezo.year", "piezo total rain": "piezo.total",
	"thunder count": "lightning.count", "thunder distance": "lightning.distance",
	"aqin temperature": "air.temp", "aqin humidity": "air.humidity", "aqin co2": "air.co2",
	"aqin pm2.5": "air.pm25", "aqin pm10": "air.pm10", "aqin pm1.0": "air.pm1", "aqin pm4.0": "air.pm4",
}

var csvChannels = []struct {
	re     *regexp.Regexp
	family string
	what   string
}{
	{regexp.MustCompile(`^ch(\d+) temperature$`), "th", "temp"},
	{regexp.MustCompile(`^ch(\d+) humidity$`), "th", "humidity"},
	{regexp.MustCompile(`^wh35 ch(\d+)hum$`), "leaf", "wetness"},
	{regexp.MustCompile(`^wn34 ch(\d+)$`), "probe", "temp"},
	{regexp.MustCompile(`^soilmoisture ch(\d+)$`), "soil", "moisture"},
	{regexp.MustCompile(`^soiltemp ch(\d+)$`), "soil", "temp"},
	{regexp.MustCompile(`^soilec ch(\d+)$`), "soil", "ec"},
	{regexp.MustCompile(`^water ch(\d+)$`), "leak", "status"},
	{regexp.MustCompile(`^pm2\.5 ch(\d+)$`), "pm25", "now"},
	{regexp.MustCompile(`^lds_air ch(\d+)$`), "depth", "air"},
	{regexp.MustCompile(`^lds_depth ch(\d+)$`), "depth", "depth"},
	{regexp.MustCompile(`^lds_heat ch(\d+)$`), "depth", "heater"},
}

var columnUnit = regexp.MustCompile(`^(.*?)\s*(?:\(([^()]*)\))?$`)

// csvColumn maps a heading such as "Outdoor Temperature(℉)" to a metric.
func csvColumn(h string) (key, unit string, ok bool) {
	p := columnUnit.FindStringSubmatch(strings.TrimSpace(h))
	if p == nil {
		return "", "", false
	}
	name := strings.ToLower(strings.TrimSpace(p[1]))
	if k, ok := csvColumns[name]; ok {
		return k, p[2], true
	}
	for _, c := range csvChannels {
		if m := c.re.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			return metrics.ChannelKey(c.family, n, c.what), p[2], true
		}
	}
	return "", "", false
}

// ParseHistory reads an SD card file into points per metric, oldest first.
// Times on the card are the gateway's local time.
func ParseHistory(r io.Reader, loc *time.Location, u Units) (map[string][]Point, error) {
	cr := csv.NewReader(&cleaner{r: r})
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	head, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("reading the heading: %w", err)
	}
	type column struct {
		key  string
		kind metrics.Kind
		unit string
	}
	cols := make([]column, len(head))
	when := -1
	for i, h := range head {
		if strings.EqualFold(strings.Trim(h, " \ufeff"), "time") {
			when = i
			continue
		}
		if key, unit, ok := csvColumn(h); ok {
			m, _ := metrics.Lookup(key)
			cols[i] = column{key, m.Kind, unit}
		}
	}
	if when < 0 {
		return nil, errors.New("no Time column")
	}
	out := map[string][]Point{}
	last := int64(-1 << 62)
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) { // a torn row from a power cut
				continue
			}
			return out, err
		}
		if when >= len(rec) {
			continue
		}
		t, err := time.ParseInLocation("2006-01-02 15:04", strings.TrimSpace(rec[when]), loc)
		// Rows stepping backwards are the repeated hour when clocks go back,
		// or a clock that was briefly wrong. Either way the order is unknown.
		if err != nil || t.Unix() <= last {
			continue
		}
		last = t.Unix()
		for i, s := range rec {
			if i >= len(cols) || cols[i].key == "" {
				continue
			}
			c := cols[i]
			var v float64
			var ok bool
			if c.kind == metrics.Bool {
				v, ok = boolean(s)
			} else if v, _, ok = split(s); ok {
				v = canonical(c.kind, v, c.unit, u)
			}
			if ok {
				out[c.key] = append(out[c.key], Point{last, v})
			}
		}
	}
}

// cleaner drops the NUL bytes that power cuts leave in card files.
type cleaner struct{ r io.Reader }

func (c *cleaner) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	k := 0
	for _, b := range p[:n] {
		if b != 0 {
			p[k] = b
			k++
		}
	}
	return k, err
}
