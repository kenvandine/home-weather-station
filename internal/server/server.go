// Package server is the web UI and its read-only JSON API.
package server

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kenvandine/home-weather-station/internal/collector"
	"github.com/kenvandine/home-weather-station/internal/metrics"
	"github.com/kenvandine/home-weather-station/internal/store"
)

// Server answers HTTP requests.
type Server struct {
	Name      string
	Version   string
	Collector *collector.Collector
	Store     *store.Store
	Web       fs.FS
	Log       *slog.Logger
}

// Handler routes requests. Pages use relative URLs, so a reverse proxy may
// serve this under any path.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/live", s.live)
	mux.HandleFunc("GET /api/metrics", s.metrics)
	mux.HandleFunc("GET /api/summary", s.summary)
	mux.HandleFunc("GET /api/series", s.series)
	mux.HandleFunc("GET /api/export.csv", s.export)
	mux.HandleFunc("GET /api/windrose", s.windrose)
	mux.HandleFunc("GET /api/station", s.station)
	mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	files := http.FileServerFS(s.Web)
	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.Log.Debug("writing a response", "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("reading history", "err", err)
	http.Error(w, "could not read history", http.StatusInternalServerError)
}

func (s *Server) live(w http.ResponseWriter, _ *http.Request) {
	snap := s.Collector.Snapshot()
	s.reply(w, struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Now     int64  `json:"now"`
		collector.Snapshot
	}{s.Name, s.Version, time.Now().Unix(), snap})
}

// manifest lets browsers install the page as an app, named after the station.
func (s *Server) manifest(w http.ResponseWriter, _ *http.Request) {
	type icon struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose,omitempty"`
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	err := json.NewEncoder(w).Encode(map[string]any{
		"id":               "./",
		"name":             s.Name,
		"short_name":       s.Name,
		"description":      "Current conditions and history from your weather station",
		"start_url":        "./",
		"scope":            "./",
		"display":          "standalone",
		"background_color": "#edf1f4",
		"theme_color":      "#edf1f4",
		"icons": []icon{
			{"icon-192.png", "192x192", "image/png", ""},
			{"icon-512.png", "512x512", "image/png", ""},
			{"icon-maskable-512.png", "512x512", "image/png", "maskable"},
		},
	})
	if err != nil {
		s.Log.Debug("writing a response", "err", err)
	}
}

type metricInfo struct {
	metrics.Meta
	store.Span
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	spans, err := s.Store.Spans()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := []metricInfo{}
	for k, sp := range spans {
		if m, ok := metrics.Lookup(k); ok {
			out = append(out, metricInfo{m, sp})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := metrics.Rank(out[i].Key), metrics.Rank(out[j].Key)
		if a != b {
			return a < b
		}
		return channelOrder(out[i].Key) < channelOrder(out[j].Key)
	})
	s.reply(w, out)
}

// channelOrder sorts th.ch2.temp before th.ch2.humidity and before th.ch10.
func channelOrder(key string) string {
	p := strings.Split(key, ".")
	if len(p) != 3 {
		return key
	}
	first := "1"
	switch p[2] {
	case "temp", "moisture", "now", "depth", "battery":
		first = "0"
	}
	return fmt.Sprintf("%s.%6s.%s%s", p[0], p[1], first, p[2])
}

// keys reads the key parameter, a comma-separated list of known metrics.
func keys(r *http.Request, limit int) ([]string, error) {
	var out []string
	for _, k := range strings.Split(r.FormValue("key"), ",") {
		if k == "" {
			continue
		}
		if _, ok := metrics.Lookup(k); !ok {
			return nil, fmt.Errorf("unknown metric %q", k)
		}
		out = append(out, k)
	}
	if len(out) == 0 || len(out) > limit {
		return nil, fmt.Errorf("key must name between 1 and %d metrics", limit)
	}
	return out, nil
}

type summary struct {
	Today *store.Extremes `json:"today,omitempty"`
	// Change is the difference from three hours ago.
	Change *float64 `json:"change,omitempty"`
	// Day is the last 24 hours, for a small chart.
	Day []store.Bucket `json:"day"`
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	ks, err := keys(r, 100)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	loc := s.Collector.Location()
	now := time.Now()
	midnight := store.Day.Start(now, loc)
	live := s.Collector.Snapshot().Values
	out := map[string]summary{}
	for _, k := range ks {
		m, _ := metrics.Lookup(k)
		var e summary
		res := store.FiveMin
		if m.Agg == metrics.Sum || m.Agg == metrics.Max {
			res = store.Hour
		}
		if e.Day, err = s.Store.Series(k, now.Add(-24*time.Hour), now.Add(time.Minute), res, loc); err != nil {
			s.fail(w, err)
			return
		}
		if m.Source == "" && m.Kind != metrics.Direction {
			x, ok, err := s.Store.Extremes(k, midnight)
			if err != nil {
				s.fail(w, err)
				return
			}
			if ok {
				e.Today = &x
			}
			v, have := live[k]
			if old, ok := s.Store.At(k, now.Add(-3*time.Hour), 30*time.Minute); ok && have {
				d := v - old
				e.Change = &d
			}
		}
		out[k] = e
	}
	s.reply(w, out)
}

type query struct {
	keys     []string
	from, to time.Time
	res      store.Resolution
	auto     bool
	loc      *time.Location
}

func when(s string, def time.Time) (time.Time, error) {
	if s == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 1<<35 {
		return def, fmt.Errorf("times must be Unix seconds, not %q", s)
	}
	return time.Unix(n, 0), nil
}

func (s *Server) parse(r *http.Request) (q query, err error) {
	if q.keys, err = keys(r, 16); err != nil {
		return
	}
	q.loc = s.Collector.Location()
	now := time.Now()
	if q.to, err = when(r.FormValue("to"), now); err != nil {
		return
	}
	if q.from, err = when(r.FormValue("from"), q.to.Add(-24*time.Hour)); err != nil {
		return
	}
	if !q.from.Before(q.to) {
		return q, fmt.Errorf("from must be before to")
	}
	span := q.to.Sub(q.from)
	q.res = store.Resolution(r.FormValue("res"))
	if q.res == "" || q.res == "auto" {
		q.res, q.auto = store.Auto(span), true
		// Fine detail is only kept for a while; older spans go hourly.
		if q.res == store.Minute || q.res == store.FiveMin {
			for _, k := range q.keys {
				if t, ok := s.Store.RawSince(k); ok && q.from.Before(t.Add(-time.Hour)) {
					q.res = store.Hour
				}
			}
		}
		return
	}
	if !q.res.Valid() {
		return q, fmt.Errorf("unknown resolution %q", q.res)
	}
	if !q.res.Fits(span) {
		return q, fmt.Errorf("that range is too long to show by %s", q.res)
	}
	return
}

type series struct {
	metrics.Meta
	Points []store.Bucket `json:"points"`
}

func (s *Server) load(q query) ([]series, error) {
	out := []series{}
	for _, k := range q.keys {
		m, _ := metrics.Lookup(k)
		p, err := s.Store.Series(k, q.from, q.to, q.res, q.loc)
		if err != nil {
			return nil, err
		}
		if p == nil {
			p = []store.Bucket{}
		}
		out = append(out, series{m, p})
	}
	return out, nil
}

func (s *Server) series(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	list, err := s.load(q)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.reply(w, map[string]any{"from": q.from.Unix(), "to": q.to.Unix(), "res": q.res, "auto": q.auto, "series": list})
}

// export writes the same buckets as series, in canonical metric units.
func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	list, err := s.load(q)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="weather-%s-%s.csv"`,
		q.from.In(q.loc).Format("20060102"), q.res))
	cw := csv.NewWriter(w)
	head := []string{"time"}
	at := map[int64][]string{}
	n := 0
	for _, l := range list {
		n += columns(l.Meta)
	}
	col := 0
	for _, l := range list {
		name := l.Key
		if u := unitNames[l.Kind]; u != "" {
			name += " (" + u + ")"
		}
		head = append(head, name)
		if columns(l.Meta) == 3 {
			head = append(head, l.Key+" low", l.Key+" high")
		}
		for _, b := range l.Points {
			if at[b.T] == nil {
				at[b.T] = make([]string, n)
			}
			at[b.T][col] = number(b.V)
			if columns(l.Meta) == 3 {
				at[b.T][col+1], at[b.T][col+2] = number(b.Min), number(b.Max)
			}
		}
		col += columns(l.Meta)
	}
	_ = cw.Write(head)
	times := make([]int64, 0, len(at))
	for t := range at {
		times = append(times, t)
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	for _, t := range times {
		_ = cw.Write(append([]string{time.Unix(t, 0).In(q.loc).Format(time.RFC3339)}, at[t]...))
	}
	cw.Flush()
}

func columns(m metrics.Meta) int {
	if m.Agg == metrics.Mean {
		return 3
	}
	return 1
}

func number(v float64) string {
	return strconv.FormatFloat(float64(int64(v*1000+sign(v)*0.5))/1000, 'f', -1, 64)
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

var unitNames = map[metrics.Kind]string{
	metrics.Temp: "°C", metrics.Percent: "%", metrics.Pressure: "hPa", metrics.VPD: "kPa", metrics.Speed: "m/s",
	metrics.Direction: "°", metrics.Rain: "mm", metrics.RainRate: "mm/h", metrics.Irradiance: "W/m²",
	metrics.UVRad: "µW/m²", metrics.Distance: "km", metrics.Depth: "mm", metrics.PPM: "ppm",
	metrics.PM: "µg/m³", metrics.EC: "µS/cm", metrics.Volt: "V",
}

func (s *Server) windrose(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	to, err := when(r.FormValue("to"), now)
	if err == nil {
		var from time.Time
		if from, err = when(r.FormValue("from"), to.Add(-24*time.Hour)); err == nil && from.Before(to) {
			rose, err := s.Store.WindRose(from, to)
			if err != nil {
				s.fail(w, err)
				return
			}
			s.reply(w, rose)
			return
		}
	}
	http.Error(w, "from must be before to, both in Unix seconds", http.StatusBadRequest)
}

func (s *Server) station(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("refresh") != "" {
		if err := s.Collector.RefreshStation(r.Context()); err != nil {
			s.Log.Warn("refreshing station details", "err", err)
		}
	}
	s.reply(w, s.Collector.Station())
}
