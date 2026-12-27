// Package collector polls the gateway, records readings and fills gaps from
// the gateway's SD card.
package collector

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kenvandine/home-weather-station/internal/config"
	"github.com/kenvandine/home-weather-station/internal/gateway"
	"github.com/kenvandine/home-weather-station/internal/metrics"
	"github.com/kenvandine/home-weather-station/internal/store"
)

// Station is the slow-changing side of the gateway: identity, sensors and
// settings. Credentials are already redacted from Settings.
type Station struct {
	Updated  int64            `json:"updated"`
	Model    string           `json:"model"`
	Firmware string           `json:"firmware"`
	Sensors  []gateway.Sensor `json:"sensors"`
	// Settings holds each endpoint's response, keyed by name.
	Settings map[string]any `json:"settings"`
	Card     *gateway.Card  `json:"card"`
}

// Import reports progress of a history import from the SD card.
type Import struct {
	Running  bool   `json:"running"`
	File     string `json:"file,omitempty"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Added    int    `json:"added"`
	Finished int64  `json:"finished,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Snapshot is the latest state, safe to hand out.
type Snapshot struct {
	Configured bool               `json:"configured"`
	Online     bool               `json:"online"`
	Error      string             `json:"error,omitempty"`
	TS         int64              `json:"ts"`
	Timezone   string             `json:"timezone"`
	Units      gateway.Units      `json:"units"`
	Values     map[string]float64 `json:"values"`
	Names      map[string]string  `json:"names"`
	LastStrike string             `json:"lastStrike,omitempty"`
	Unknown    []gateway.Unknown  `json:"unknown"`
	// RainGauge is "rain" or "piezo", whichever the gateway trusts.
	RainGauge string `json:"rainGauge"`
	Import    Import `json:"import"`
}

// settingsEndpoints are read for the station page. A gateway without a given
// sensor or feature may not answer some of them.
var settingsEndpoints = map[string]string{
	"device": "get_device_info", "network": "get_network_info", "units": "get_units_info",
	"version": "get_version", "services": "get_ws_settings", "rain": "get_rain_totals",
	"piezo": "get_piezo_rain", "calibration": "get_calibration_data", "soil": "get_cli_soilad",
	"channels": "get_cli_multiCh", "probes": "get_cli_wh34", "pm25": "get_cli_pm25",
	"co2": "get_cli_co2", "levels": "get_cli_lds",
}

const (
	sensorsEvery = 5 * time.Minute
	stationEvery = 30 * time.Minute
	// outage is how long a silence has to be before the SD card is asked to
	// fill it in.
	outage = 10 * time.Minute
)

// Collector runs until its context ends.
type Collector struct {
	cfg   config.Config
	gw    *gateway.Client
	store *store.Store
	log   *slog.Logger

	mu       sync.RWMutex
	snap     Snapshot
	station  Station
	loc      *time.Location
	priority string
	pending  window

	refreshMu sync.Mutex
	importing sync.Mutex
}

// New prepares a collector; gw is nil when no gateway is configured.
func New(cfg config.Config, gw *gateway.Client, st *store.Store, log *slog.Logger) *Collector {
	c := &Collector{cfg: cfg, gw: gw, store: st, log: log, loc: time.Local}
	c.snap = Snapshot{Configured: gw != nil, Units: gateway.DefaultUnits, RainGauge: "rain",
		Values: map[string]float64{}, Names: map[string]string{}, Unknown: []gateway.Unknown{}}
	c.station = Station{Sensors: []gateway.Sensor{}, Settings: map[string]any{}}
	// Until the gateway answers, use the zone it gave last time.
	for _, tz := range []string{cfg.Timezone, st.State("timezone")} {
		if tz == "" {
			continue
		}
		if l, err := time.LoadLocation(tz); err == nil {
			c.loc = l
			break
		}
	}
	c.snap.Timezone = zoneName(c.loc)
	return c
}

func zoneName(l *time.Location) string {
	if l == time.Local && l.String() == "Local" {
		return ""
	}
	return l.String()
}

// Snapshot returns the latest state.
func (c *Collector) Snapshot() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snap // maps and slices inside are replaced, never edited
}

// Station returns the latest station details.
func (c *Collector) Station() Station {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.station
}

// Location is the time zone that days start in.
func (c *Collector) Location() *time.Location {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loc
}

// Run polls until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	if c.gw == nil {
		c.log.Warn("no gateway configured; waiting for one to be set")
		<-ctx.Done()
		return
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.prune(ctx)
	}()

	poll := time.NewTicker(time.Duration(c.cfg.PollInterval) * time.Second)
	defer poll.Stop()
	var sensorsAt, stationAt, lastOK time.Time
	for {
		now := time.Now()
		if now.Sub(stationAt) >= stationEvery {
			if err := c.RefreshStation(ctx); err == nil {
				stationAt, sensorsAt = now, now
			}
		} else if now.Sub(sensorsAt) >= sensorsEvery {
			if c.refreshSensors(ctx) == nil {
				sensorsAt = now
			}
		}
		if c.poll(ctx) {
			// The first contact, and the return after an outage, are when the
			// card may know things we do not.
			if c.cfg.ImportSD && now.Sub(lastOK) > outage {
				wg.Add(1)
				go func() {
					defer wg.Done()
					c.importCard(ctx)
				}()
			}
			lastOK = now
		}
		select {
		case <-ctx.Done():
			c.flush(time.Now(), true)
			return
		case <-poll.C:
		}
	}
}

func (c *Collector) poll(ctx context.Context) bool {
	c.mu.RLock()
	units := c.snap.Units
	c.mu.RUnlock()
	live, _, err := c.gw.Live(ctx, units)
	now := time.Now()
	if ctx.Err() != nil {
		return false
	}

	c.mu.Lock()
	if err != nil {
		if c.snap.Online || c.snap.Error == "" {
			c.log.Warn("gateway is not answering", "err", err)
		}
		c.snap.Online = false
		c.snap.Error = err.Error()
		c.mu.Unlock()
		return false
	}
	if !c.snap.Online {
		c.log.Info("reading the gateway", "readings", len(live.Values))
	}
	c.snap.Online, c.snap.Error, c.snap.TS = true, "", now.Unix()
	c.snap.Values, c.snap.Names, c.snap.LastStrike = live.Values, live.Names, live.LastStrike
	sort.Slice(live.Unknown, func(i, j int) bool {
		a, b := live.Unknown[i], live.Unknown[j]
		return a.Block+a.ID < b.Block+b.ID
	})
	c.snap.Unknown = append([]gateway.Unknown{}, live.Unknown...)
	c.snap.RainGauge = rainGauge(live.Values, c.priority)
	c.mu.Unlock()

	c.pending.add(live.Values)
	c.flush(now, false)
	return true
}

// rainGauge picks between a tipping bucket and a piezo gauge, honoring the
// priority set on the gateway when both are present.
func rainGauge(v map[string]float64, priority string) string {
	_, tip := v["rain.day"]
	_, piezo := v["piezo.day"]
	if piezo && (!tip || priority == "2") {
		return "piezo"
	}
	return "rain"
}

func (c *Collector) flush(now time.Time, force bool) {
	values, ok := c.pending.take(now, time.Duration(c.cfg.RecordInterval)*time.Second, force)
	if !ok {
		return
	}
	if err := c.store.Insert(now, values); err != nil {
		c.log.Error("saving readings", "err", err)
	}
}

// window combines the polls between two saves, so that a gust seen only once
// is still recorded.
type window struct {
	started time.Time
	n       map[string]float64
	sum     map[string]float64
	max     map[string]float64
	x, y    map[string]float64
	last    map[string]float64
}

func (w *window) add(v map[string]float64) {
	if w.n == nil {
		*w = window{started: w.started, n: map[string]float64{}, sum: map[string]float64{}, max: map[string]float64{},
			x: map[string]float64{}, y: map[string]float64{}, last: map[string]float64{}}
	}
	for k, f := range v {
		if w.n[k] == 0 || f > w.max[k] {
			w.max[k] = f
		}
		w.n[k]++
		w.sum[k] += f
		w.last[k] = f
		r := f * math.Pi / 180
		w.x[k] += math.Sin(r)
		w.y[k] += math.Cos(r)
	}
}

func (w *window) take(now time.Time, every time.Duration, force bool) (map[string]float64, bool) {
	if len(w.n) == 0 || (!force && now.Sub(w.started) < every-time.Second) {
		return nil, false
	}
	out := make(map[string]float64, len(w.n))
	for k, n := range w.n {
		m, _ := metrics.Lookup(k)
		switch {
		case m.Kind == metrics.Direction:
			d := math.Atan2(w.x[k], w.y[k]) * 180 / math.Pi
			if d < 0 {
				d += 360
			}
			out[k] = math.Round(d)
		case k == "wind.gust" || m.Kind == metrics.RainRate || m.Kind == metrics.Bool:
			out[k] = w.max[k]
		case m.Agg == metrics.Max: // running totals: the peak would hide a reset
			out[k] = w.last[k]
		default:
			out[k] = math.Round(w.sum[k]/n*1000) / 1000
		}
	}
	*w = window{started: now}
	return out, true
}

func (c *Collector) refreshSensors(ctx context.Context) error {
	list, err := c.gw.Sensors(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.station.Sensors = list
	c.mu.Unlock()
	v := map[string]float64{}
	for _, s := range list {
		if !s.Registered {
			continue
		}
		id := "sensor." + strings.ToLower(s.ID)
		if s.BatteryBars {
			v[id+".battery"] = float64(*s.Battery)
		}
		if s.Signal != nil {
			v[id+".signal"] = float64(*s.Signal)
		}
	}
	if len(v) > 0 {
		if err := c.store.Insert(time.Now(), v); err != nil {
			c.log.Error("saving sensor health", "err", err)
		}
	}
	return nil
}

// RefreshStation rereads sensors and settings. Calls close together share one
// result, to spare the gateway.
func (c *Collector) RefreshStation(ctx context.Context) error {
	if c.gw == nil {
		return nil
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if time.Now().Unix()-c.Station().Updated < 20 {
		return nil
	}
	version, err := c.gw.Object(ctx, "get_version")
	if err != nil {
		return err
	}
	settings := map[string]any{"version": gateway.Redact(version)}
	raw := map[string]any{"version": version}
	for name, path := range settingsEndpoints {
		if name == "version" {
			continue
		}
		v, err := c.gw.Any(ctx, path)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.log.Debug("no answer", "endpoint", path, "err", err)
			continue
		}
		raw[name] = v
		settings[name] = gateway.Redact(v)
	}
	var card *gateway.Card
	if m, err := c.gw.Object(ctx, "get_sdmmc_info"); err == nil && m["file_list"] != nil {
		k := gateway.ParseCard(m)
		card = &k
	}
	if err := c.refreshSensors(ctx); err != nil {
		c.log.Warn("reading the sensor list", "err", err)
	}

	object := func(name string) map[string]any { m, _ := raw[name].(map[string]any); return m }
	c.mu.Lock()
	defer c.mu.Unlock()
	c.station.Updated = time.Now().Unix()
	c.station.Settings = settings
	c.station.Card = card
	full, _ := version["version"].(string)
	full = strings.TrimSpace(strings.TrimPrefix(full, "Version:"))
	c.station.Model, c.station.Firmware = full, ""
	if m, f, ok := strings.Cut(full, "_"); ok {
		c.station.Model, c.station.Firmware = m, f
	}
	if u := object("units"); u != nil {
		c.snap.Units = gateway.ParseUnits(u)
	}
	c.priority, _ = object("rain")["rainFallPriority"].(string)
	if tz, _ := object("device")["tz_name"].(string); tz != "" && c.cfg.Timezone == "" {
		if l, err := time.LoadLocation(tz); err == nil {
			c.loc = l
			c.snap.Timezone = tz
			if err := c.store.SetState("timezone", tz); err != nil {
				c.log.Error("saving the time zone", "err", err)
			}
		}
	}
	return nil
}

func (c *Collector) setImport(f func(*Import)) {
	c.mu.Lock()
	f(&c.snap.Import)
	c.mu.Unlock()
}

// importCard copies history the database lacks from the SD card.
func (c *Collector) importCard(ctx context.Context) {
	if !c.importing.TryLock() {
		return
	}
	defer c.importing.Unlock()
	m, err := c.gw.Object(ctx, "get_sdmmc_info")
	if err != nil {
		c.log.Info("no SD card history to import", "err", err)
		return
	}
	card := gateway.ParseCard(m)
	units := c.Snapshot().Units
	loc := c.Location()

	// Months finished before the last complete import cannot have changed.
	done, _ := time.Parse("200601", c.store.State("imported-through"))
	files := []gateway.CardFile{}
	for _, f := range card.Files {
		if !f.Month.IsZero() && !f.Month.Before(done) {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	if len(files) == 0 {
		return
	}
	c.setImport(func(i *Import) { *i = Import{Running: true, Total: len(files)} })
	c.log.Info("importing SD card history", "files", len(files))
	horizon := time.Now().AddDate(0, 0, -c.cfg.RawDays)
	total, failed := 0, ""
	for n, f := range files {
		c.setImport(func(i *Import) { i.File, i.Done, i.Added = f.Name, n, total })
		added, err := c.importFile(ctx, f.Name, loc, units, card.Interval, horizon)
		if ctx.Err() != nil {
			return
		}
		total += added
		if err != nil {
			c.log.Warn("importing a history file", "file", f.Name, "err", err)
			failed = f.Name + ": " + err.Error()
		}
	}
	if failed == "" {
		if err := c.store.SetState("imported-through", files[len(files)-1].Month.Format("200601")); err != nil {
			c.log.Error("saving import progress", "err", err)
		}
	}
	c.setImport(func(i *Import) {
		*i = Import{Done: len(files), Total: len(files), Added: total, Finished: time.Now().Unix(), Error: failed}
	})
	c.log.Info("SD card history imported", "readings", total)
}

func (c *Collector) importFile(ctx context.Context, name string, loc *time.Location, u gateway.Units, every time.Duration, horizon time.Time) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	r, err := c.gw.File(ctx, name)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	points, err := gateway.ParseHistory(r, loc, u)
	if err != nil {
		return 0, err
	}
	// The live feed owns the last few minutes.
	limit := time.Now().Add(-every).Unix()
	for k, ps := range points {
		i := sort.Search(len(ps), func(i int) bool { return ps[i].T > limit })
		points[k] = ps[:i]
	}
	return c.store.Import(points, every, horizon)
}

func (c *Collector) prune(ctx context.Context) {
	for {
		n, err := c.store.Prune(time.Now().AddDate(0, 0, -c.cfg.RawDays))
		if err != nil {
			c.log.Error("trimming old readings", "err", err)
		} else if n > 0 {
			c.log.Info("trimmed old full-detail readings", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}
