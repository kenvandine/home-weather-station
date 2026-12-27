package store

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kenvandine/home-weather-station/internal/gateway"
)

var ny = func() *time.Location {
	l, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return l
}()

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "a b?.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func fill(key string, from, to time.Time, every time.Duration, f func(time.Time) float64) map[string][]gateway.Point {
	var ps []gateway.Point
	for t := from; t.Before(to); t = t.Add(every) {
		ps = append(ps, gateway.Point{T: t.Unix(), V: f(t)})
	}
	return map[string][]gateway.Point{key: ps}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAuto(t *testing.T) {
	const day = 24 * time.Hour
	for span, want := range map[time.Duration]Resolution{
		time.Hour: Minute, 6 * time.Hour: FiveMin, day: Hour, 7 * day: Hour, 30 * day: Day, 90 * day: Day, 365 * day: Week, 1200 * day: Month,
	} {
		if got := Auto(span); got != want {
			t.Errorf("Auto(%v) = %s, want %s", span, got, want)
		}
	}
}

// Days follow the station's clock, including the short and long ones.
func TestDailyBucketsAcrossDST(t *testing.T) {
	s := open(t)
	from, to := time.Date(2026, 3, 7, 0, 0, 0, 0, ny), time.Date(2026, 3, 10, 0, 0, 0, 0, ny)
	_, err := s.write(fill("temp.outdoor", from, to, 10*time.Minute, func(at time.Time) float64 { return float64(at.In(ny).Day()) }))
	must(t, err)
	b, err := s.Series("temp.outdoor", from.Add(5*time.Hour), to, Day, ny)
	must(t, err)
	if len(b) != 3 {
		t.Fatalf("%d days, want 3", len(b))
	}
	for i, x := range b {
		if d := float64(7 + i); x.V != d || x.Min != d || x.Max != d || time.Unix(x.T, 0).In(ny).Hour() != 0 {
			t.Errorf("day %v mixes in a neighbor: %+v", d, x)
		}
	}
}

func TestWeekAndMonthStart(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, ny) // a Sunday
	if got := Week.Start(at, ny); got.Day() != 21 || got.Weekday() != time.Monday {
		t.Errorf("week starts %v", got)
	}
	if got := Month.Next(Month.Start(at, ny)); got.Year() != 2027 || got.Month() != 1 || got.Day() != 1 {
		t.Errorf("next month %v", got)
	}
}

// Rainfall is worked out from the yearly counter, through a gap and a reset.
func TestRainfall(t *testing.T) {
	s := open(t)
	base := time.Date(2026, 12, 31, 20, 0, 0, 0, ny)
	for _, p := range []struct {
		h float64
		v float64
	}{{0, 100}, {0.5, 101}, {1, 102.5}, {1.5, 102.4}, {2, 102.5}, {4, 0}, {4.5, 3}, {5, 4}} {
		must(t, s.Insert(base.Add(time.Duration(p.h*float64(time.Hour))), map[string]float64{"rain.year": p.v}))
	}
	for _, res := range []Resolution{FiveMin, Hour, Day, Month} {
		b, err := s.Series("rain.amount", base, base.Add(6*time.Hour), res, ny)
		must(t, err)
		var sum float64
		for _, x := range b {
			sum += x.V
		}
		if math.Abs(sum-6.6) > 0.11 { // 2.5 before the reset and 4 after
			t.Errorf("%s total %v, want about 6.5", res, sum)
		}
	}
	b, err := s.Series("rain.amount", base.Add(5*time.Hour), base.Add(6*time.Hour), Hour, ny)
	must(t, err)
	if len(b) != 1 || math.Abs(b[0].V-1) > 1e-9 {
		t.Errorf("the first bucket ignores the reading before it: %+v", b)
	}
}

func TestImport(t *testing.T) {
	s := open(t)
	now := time.Now().Truncate(time.Hour)
	for i := 0; i < 60; i++ {
		must(t, s.Insert(now.Add(time.Duration(i-60)*time.Minute), map[string]float64{"temp.outdoor": 5}))
	}
	hist := fill("temp.outdoor", now.AddDate(0, 0, -20), now, 5*time.Minute, func(time.Time) float64 { return 10 })
	horizon := now.AddDate(0, 0, -10)
	n, err := s.Import(hist, 5*time.Minute, horizon)
	must(t, err)
	if n < 5700 || n > 5760 {
		t.Errorf("%d readings imported", n)
	}
	if n, err = s.Import(hist, 5*time.Minute, horizon); err != nil || n != 0 {
		t.Errorf("importing again added %d, %v", n, err)
	}
	// The live hour keeps its own readings.
	b, err := s.Series("temp.outdoor", now.Add(-time.Hour), now, Hour, ny)
	must(t, err)
	if len(b) != 1 || b[0].Max != 5 {
		t.Errorf("live hour %+v", b)
	}
	if since, ok := s.RawSince("temp.outdoor"); !ok || since.Before(horizon) {
		t.Errorf("raw samples reach back to %v", since)
	}
	if _, err = s.Prune(now.AddDate(0, 0, -2)); err != nil {
		t.Fatal(err)
	}
	if n, err = s.Import(hist, 5*time.Minute, now.AddDate(0, 0, -2)); err != nil || n != 0 {
		t.Errorf("importing after trimming added %d, %v", n, err)
	}
	b, err = s.Series("temp.outdoor", now.AddDate(0, 0, -21), now, Day, ny)
	must(t, err)
	if len(b) < 20 || len(b) > 22 {
		t.Errorf("%d days survive trimming", len(b))
	}
}

func TestWindDirectionWrapsAroundNorth(t *testing.T) {
	s := open(t)
	now := time.Now().Truncate(time.Hour)
	must(t, s.Insert(now, map[string]float64{"wind.dir": 350, "wind.speed": 5}))
	must(t, s.Insert(now.Add(time.Minute), map[string]float64{"wind.dir": 20, "wind.speed": 5}))
	b, err := s.Series("wind.dir", now, now.Add(time.Hour), Hour, ny)
	must(t, err)
	if len(b) != 1 || math.Abs(b[0].V-5) > 0.01 {
		t.Errorf("average of 350 and 20 is %+v, want 5", b)
	}
	r, err := s.WindRose(now, now.Add(time.Hour))
	must(t, err)
	if r.Share[0][2] != 1 {
		t.Errorf("rose %+v", r)
	}
}

func TestReopen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "w.db")
	for i := 0; i < 2; i++ {
		s, err := Open(p)
		must(t, err)
		must(t, s.Insert(time.Now().Add(time.Duration(i)*time.Second), map[string]float64{"uv.index": 3}))
		sp, err := s.Spans()
		must(t, err)
		if len(sp) != 1 {
			t.Errorf("spans %v", sp)
		}
		s.Close()
	}
}
