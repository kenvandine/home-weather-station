package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kenvandine/home-weather-station/internal/collector"
	"github.com/kenvandine/home-weather-station/internal/config"
	"github.com/kenvandine/home-weather-station/internal/fakegw"
	"github.com/kenvandine/home-weather-station/internal/gateway"
	"github.com/kenvandine/home-weather-station/internal/store"
	"github.com/kenvandine/home-weather-station/web"
)

type app struct {
	t   *testing.T
	url string
}

func (a app) get(path string) (int, string) {
	a.t.Helper()
	r, err := http.Get(a.url + path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

func (a app) json(path string, v any) {
	a.t.Helper()
	code, body := a.get(path)
	if code != 200 {
		a.t.Fatalf("%s: %d %s", path, code, body)
	}
	if err := json.Unmarshal([]byte(body), v); err != nil {
		a.t.Fatal(err)
	}
}

// start runs the whole service against a pretend GW3000 with a password and
// some history on its card.
func start(t *testing.T) (app, *httptest.Server) {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	g := &fakegw.Gateway{Loc: loc, Since: time.Now().AddDate(0, 0, -20), Now: time.Now, Password: "pw"}
	gw := httptest.NewServer(g)
	files := httptest.NewServer(g.Files())
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.RawDays = 7
	cfg.Gateway = strings.TrimPrefix(gw.URL, "http://")
	client := gateway.New(cfg.Gateway, "pw")
	client.SetFilesURL(files.URL)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	col := collector.New(cfg, client, st, log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { col.Run(ctx); close(done) }()
	srv := httptest.NewServer((&Server{Name: "Test", Version: "t", Collector: col, Store: st, Web: web.FS, Log: log}).Handler())
	t.Cleanup(func() {
		cancel()
		<-done
		srv.Close()
		gw.Close()
		files.Close()
		st.Close()
	})
	a := app{t, srv.URL}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var l collector.Snapshot
		a.json("/api/live", &l)
		if l.Import.Finished > 0 {
			if l.Import.Error != "" || !l.Online || l.Timezone != "America/New_York" || l.RainGauge != "piezo" {
				t.Fatalf("%+v", l)
			}
			return a, gw
		}
		if time.Now().After(end) {
			t.Fatalf("history was not imported: %+v", l.Import)
		}
	}
}

func TestEndToEnd(t *testing.T) {
	a, _ := start(t)
	if code, body := a.get("/healthz"); code != 200 || body != "ok\n" {
		t.Error("healthz", code, body)
	}
	for _, p := range []string{"/", "/app.js", "/style.css", "/barlow-400.woff2"} {
		if code, _ := a.get(p); code != 200 {
			t.Error(p, code)
		}
	}

	now := time.Now().Unix()
	type reply struct {
		Res    string
		Series []struct {
			Key    string
			Points []store.Bucket
		}
	}
	for _, c := range []struct {
		days int64
		res  string
		min  int
	}{{1, "hour", 24}, {7, "hour", 160}, {30, "day", 19}, {365, "week", 3}, {2000, "month", 1}} {
		var r reply
		a.json("/api/series?key=temp.outdoor,piezo.amount&from="+itoa(now-c.days*86400)+"&to="+itoa(now), &r)
		if r.Res != c.res || len(r.Series) != 2 || len(r.Series[0].Points) < c.min {
			t.Errorf("%d days came back by %s with %d points", c.days, r.Res, len(r.Series[0].Points))
		}
	}
	// Fine detail falls back to hourly once the raw readings are gone.
	var r reply
	a.json("/api/series?key=temp.outdoor&from="+itoa(now-15*86400)+"&to="+itoa(now-15*86400+4*3600), &r)
	if r.Res != "hour" || len(r.Series[0].Points) == 0 {
		t.Errorf("old detail: %+v", r)
	}
	a.json("/api/series?key=temp.outdoor&from="+itoa(now-5*86400)+"&to="+itoa(now-5*86400+4*3600), &r)
	if r.Res != "5min" || len(r.Series[0].Points) < 40 {
		t.Errorf("recent detail: %s, %d points", r.Res, len(r.Series[0].Points))
	}

	for _, q := range []string{"key=nope", "key=", "key=solar&from=9&to=5", "key=solar&from=x", "key=solar&res=blink", "key=solar&res=minute&from=0"} {
		if code, _ := a.get("/api/series?" + q); code != 400 {
			t.Errorf("series?%s gave %d", q, code)
		}
	}

	_, body := a.get("/api/export.csv?key=temp.outdoor,wind.dir&res=day&from=" + itoa(now-10*86400))
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(rows) < 10 || len(rows[0]) != 5 {
		t.Errorf("export: %v %v", rows, err)
	}

	code, body := a.get("/api/station")
	if code != 200 || strings.Contains(body, "not-a-real") || strings.Contains(body, "bm90LXJlYWw") {
		t.Error("the station page leaks a password")
	}
	for _, want := range []string{"KEXAMPLE1", "GW3000B", "202", "5106"} {
		if !strings.Contains(body, want) {
			t.Errorf("station details lack %q", want)
		}
	}
	var s map[string]summary
	a.json("/api/summary?key=temp.outdoor,piezo.amount,wind.speed", &s)
	if s["temp.outdoor"].Today == nil || s["temp.outdoor"].Change == nil || len(s["temp.outdoor"].Day) < 250 || len(s["piezo.amount"].Day) < 23 {
		t.Errorf("summary: %+v", s)
	}
}

func TestWithoutGateway(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer((&Server{Collector: collector.New(config.Default(), nil, st, log), Store: st, Web: web.FS, Log: log}).Handler())
	defer srv.Close()
	a := app{t, srv.URL}
	for _, p := range []string{"/api/live", "/api/metrics", "/api/station", "/api/summary?key=solar", "/api/series?key=solar", "/api/windrose"} {
		if code, body := a.get(p); code != 200 {
			t.Errorf("%s: %d %s", p, code, body)
		}
	}
}

// TestInstallable checks the parts browsers need to install the page, and that
// the service worker keeps every file the page loads.
func TestInstallable(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer((&Server{Name: "Our \"yard\"", Web: web.FS, Log: log}).Handler())
	defer srv.Close()
	a := app{t, srv.URL}
	_, body := a.get("/manifest.webmanifest")
	var m struct {
		Name  string
		Icons []struct{ Src string }
	}
	if err := json.Unmarshal([]byte(body), &m); err != nil || m.Name != "Our \"yard\"" || len(m.Icons) != 3 {
		t.Errorf("manifest: %v %s", err, body)
	}
	for _, i := range m.Icons {
		if code, _ := a.get("/" + i.Src); code != 200 {
			t.Error(i.Src, code)
		}
	}
	_, sw := a.get("/sw.js")
	for _, pattern := range []string{"*.js", "*.css", "*.woff2"} {
		files, _ := fs.Glob(web.FS, pattern)
		for _, f := range files {
			if f != "sw.js" && !strings.Contains(sw, "'"+f+"'") {
				t.Errorf("sw.js does not keep %s", f)
			}
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
