package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/kenvandine/home-weather-station/internal/metrics"
)

// Resolution is the size of a chart bucket.
type Resolution string

// Resolutions, finest first.
const (
	Minute  Resolution = "minute"
	FiveMin Resolution = "5min"
	Hour    Resolution = "hour"
	Day     Resolution = "day"
	Week    Resolution = "week"
	Month   Resolution = "month"
)

// maxPoints keeps a hand-picked resolution from returning a flood.
const maxPoints = 6000

var sizes = map[Resolution]time.Duration{
	Minute: time.Minute, FiveMin: 5 * time.Minute, Hour: time.Hour,
	Day: 24 * time.Hour, Week: 7 * 24 * time.Hour, Month: 30 * 24 * time.Hour,
}

// Valid reports whether r is a known resolution.
func (r Resolution) Valid() bool { return sizes[r] > 0 }

// Fits reports whether a span at r stays within a sane number of points.
func (r Resolution) Fits(span time.Duration) bool { return span/sizes[r] <= maxPoints }

// Auto picks the resolution that suits a span: hourly for days, then daily,
// weekly and monthly as it widens, and finer than hourly for part of a day.
func Auto(span time.Duration) Resolution {
	const day = 24 * time.Hour
	switch {
	case span <= 2*time.Hour:
		return Minute
	case span < 20*time.Hour:
		return FiveMin
	case span <= 10*day:
		return Hour
	case span <= 120*day:
		return Day
	case span <= 750*day:
		return Week
	}
	return Month
}

// Start returns the beginning of the bucket holding t, in loc.
func (r Resolution) Start(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	y, m, d := t.Date()
	switch r {
	case Day:
		return time.Date(y, m, d, 0, 0, 0, 0, loc)
	case Week: // weeks start on Monday
		return time.Date(y, m, d-(int(t.Weekday())+6)%7, 0, 0, 0, 0, loc)
	case Month:
		return time.Date(y, m, 1, 0, 0, 0, 0, loc)
	}
	return time.Unix(floor(t.Unix(), int64(sizes[r].Seconds())), 0).In(loc)
}

// Next returns the start of the bucket after the one starting at t.
func (r Resolution) Next(t time.Time) time.Time {
	switch r {
	case Day:
		return t.AddDate(0, 0, 1)
	case Week:
		return t.AddDate(0, 0, 7)
	case Month:
		return t.AddDate(0, 1, 0)
	}
	return t.Add(sizes[r])
}

// Bucket is one point on a chart. V is the value to draw: a mean, a peak, a
// direction or a total, depending on the metric.
type Bucket struct {
	T   int64   `json:"t"`
	V   float64 `json:"v"`
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// Series returns buckets of res covering from up to but not including to.
func (s *Store) Series(key string, from, to time.Time, res Resolution, loc *time.Location) ([]Bucket, error) {
	m, ok := metrics.Lookup(key)
	if !ok || !res.Valid() {
		return nil, fmt.Errorf("unknown metric %q or resolution %q", key, res)
	}
	source := key
	if m.Source != "" {
		source = m.Source
	}
	id, ok := s.id(source)
	if !ok {
		return nil, nil
	}
	start := res.Start(from, loc)
	rows, err := s.scan(id, start.Unix(), to.Unix(), sizes[res] < time.Hour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// A counter's first increment is measured from the reading before it.
	var prev float64
	var primed bool
	if m.Agg == metrics.Sum {
		if prev, primed, err = s.before(id, start.Unix()); err != nil {
			return nil, err
		}
	}

	var out []Bucket
	var cur agg
	var total float64
	bs, be := start, res.Next(start)
	flush := func() {
		if cur.n == 0 {
			return
		}
		b := Bucket{T: bs.Unix(), Min: cur.min, Max: cur.max}
		switch m.Agg {
		case metrics.Sum:
			b.V, b.Min, b.Max = total, total, total
		case metrics.Max:
			b.V = cur.max
		case metrics.Vector:
			b.V = direction(cur.x, cur.y)
			b.Min, b.Max = b.V, b.V
		default:
			b.V = cur.sum / float64(cur.n)
		}
		out = append(out, b)
	}
	for rows.Next() {
		ts, a, err := rows.scan()
		if err != nil {
			return nil, err
		}
		if ts >= be.Unix() {
			flush()
			cur, total = agg{}, 0
			bs = res.Start(time.Unix(ts, 0), loc)
			be = res.Next(bs)
		}
		if m.Agg == metrics.Sum {
			if primed {
				total += increase(prev, a.last, m.Tolerance)
			} else { // the first readings ever: count growth within them
				total += a.last - a.min
			}
			prev, primed = a.last, true
		}
		cur.merge(a)
	}
	flush()
	return out, rows.Err()
}

// increase is how much a counter grew from prev to cur. A drop is a reset, and
// what it shows since then is new; a drop within tolerance is just rounding.
func increase(prev, cur, tolerance float64) float64 {
	if cur >= prev {
		return cur - prev
	}
	if prev-cur <= tolerance {
		return 0
	}
	return cur
}

func (s *Store) before(id, ts int64) (float64, bool, error) {
	var v float64
	err := s.db.QueryRow("SELECT v FROM sample WHERE metric=? AND ts<? ORDER BY ts DESC LIMIT 1", id, ts).Scan(&v)
	if err == sql.ErrNoRows {
		err = s.db.QueryRow("SELECT last FROM hourly WHERE metric=? AND ts<? ORDER BY ts DESC LIMIT 1", id, floor(ts, hour)).Scan(&v)
	}
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return v, err == nil, err
}

type rows struct {
	*sql.Rows
	raw bool
}

func (s *Store) scan(id, from, to int64, raw bool) (*rows, error) {
	q := "SELECT ts, n, sum, min, max, last, last_ts, x, y FROM hourly WHERE metric=? AND ts>=? AND ts<? ORDER BY ts"
	if raw {
		q = "SELECT ts, v FROM sample WHERE metric=? AND ts>=? AND ts<? ORDER BY ts"
	}
	r, err := s.db.Query(q, id, from, to)
	if err != nil {
		return nil, err
	}
	return &rows{r, raw}, nil
}

func (r *rows) scan() (ts int64, a agg, err error) {
	if r.raw {
		var v float64
		err = r.Scan(&ts, &v)
		a.add(ts, v)
		return
	}
	err = r.Scan(&ts, &a.n, &a.sum, &a.min, &a.max, &a.last, &a.lastTS, &a.x, &a.y)
	return
}

// RawSince reports how far back raw samples of key go. ok is false if none.
func (s *Store) RawSince(key string) (t time.Time, ok bool) {
	if m, known := metrics.Lookup(key); known && m.Source != "" {
		key = m.Source
	}
	id, known := s.id(key)
	if !known {
		return t, false
	}
	var ts int64
	if s.db.QueryRow("SELECT ts FROM sample WHERE metric=? ORDER BY ts LIMIT 1", id).Scan(&ts) != nil {
		return t, false
	}
	return time.Unix(ts, 0), true
}

// Extremes holds the low and high of a metric and when they happened.
type Extremes struct {
	Min   float64 `json:"min"`
	MinAt int64   `json:"minAt"`
	Max   float64 `json:"max"`
	MaxAt int64   `json:"maxAt"`
}

// Extremes finds the low and high among raw samples since from.
func (s *Store) Extremes(key string, from time.Time) (e Extremes, ok bool, err error) {
	id, known := s.id(key)
	if !known {
		return e, false, nil
	}
	const q = "SELECT ts, v FROM sample WHERE metric=? AND ts>=? ORDER BY v %s, ts LIMIT 1"
	err = s.db.QueryRow(fmt.Sprintf(q, "ASC"), id, from.Unix()).Scan(&e.MinAt, &e.Min)
	if err == nil {
		err = s.db.QueryRow(fmt.Sprintf(q, "DESC"), id, from.Unix()).Scan(&e.MaxAt, &e.Max)
	}
	if err == sql.ErrNoRows {
		return e, false, nil
	}
	return e, err == nil, err
}

// At returns the raw reading of key nearest before t, no older than within.
func (s *Store) At(key string, t time.Time, within time.Duration) (float64, bool) {
	id, known := s.id(key)
	if !known {
		return 0, false
	}
	var v float64
	err := s.db.QueryRow("SELECT v FROM sample WHERE metric=? AND ts<=? AND ts>=? ORDER BY ts DESC LIMIT 1",
		id, t.Unix(), t.Add(-within).Unix()).Scan(&v)
	return v, err == nil
}

// Rose is wind split by direction and speed: Share[d][b] is the fraction of
// time the wind blew from sector d (of 16, clockwise from north) in band b.
type Rose struct {
	// Bands are the lower bounds of the speed bands, in m/s.
	Bands []float64   `json:"bands"`
	Share [][]float64 `json:"share"`
	// Calm is the fraction of time below the first band.
	Calm float64 `json:"calm"`
}

var roseBands = []float64{0.5, 2, 4, 7, 11}

// WindRose builds a rose from hourly averages, or raw samples for short spans.
func (s *Store) WindRose(from, to time.Time) (Rose, error) {
	res := Hour
	if to.Sub(from) <= 3*24*time.Hour {
		res = FiveMin
	}
	r := Rose{Bands: roseBands, Share: make([][]float64, 16)}
	for i := range r.Share {
		r.Share[i] = make([]float64, len(roseBands))
	}
	speed, err := s.Series("wind.speed", from, to, res, time.UTC)
	if err != nil {
		return r, err
	}
	dir, err := s.Series("wind.dir", from, to, res, time.UTC)
	if err != nil {
		return r, err
	}
	at := make(map[int64]float64, len(dir))
	for _, d := range dir {
		at[d.T] = d.V
	}
	var n float64
	for _, b := range speed {
		d, ok := at[b.T]
		if !ok {
			continue
		}
		n++
		band := -1
		for i, lo := range roseBands {
			if b.V >= lo {
				band = i
			}
		}
		if band < 0 {
			r.Calm++
			continue
		}
		r.Share[int(d/22.5+0.5)%16][band]++
	}
	if n > 0 {
		r.Calm /= n
		for _, bands := range r.Share {
			for i := range bands {
				bands[i] /= n
			}
		}
	}
	return r, nil
}
