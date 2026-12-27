// Package store keeps readings in SQLite: raw samples for the recent past and
// hourly aggregates forever. Longer buckets are built from the hourly rows.
package store

import (
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"sort"
	"sync"
	"time"

	_ "modernc.org/sqlite" // database driver

	"github.com/kenvandine/home-weather-station/internal/gateway"
	"github.com/kenvandine/home-weather-station/internal/metrics"
)

const schema = `
CREATE TABLE IF NOT EXISTS metric (
	id  INTEGER PRIMARY KEY,
	key TEXT NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS sample (
	metric INTEGER NOT NULL,
	ts     INTEGER NOT NULL,
	v      REAL NOT NULL,
	PRIMARY KEY (metric, ts)
) WITHOUT ROWID;
-- One row per metric per UTC hour. x and y are the summed unit vectors of
-- directions; last is the reading at last_ts, the newest in the hour.
CREATE TABLE IF NOT EXISTS hourly (
	metric  INTEGER NOT NULL,
	ts      INTEGER NOT NULL,
	n       INTEGER NOT NULL,
	sum     REAL NOT NULL,
	min     REAL NOT NULL,
	max     REAL NOT NULL,
	last    REAL NOT NULL,
	last_ts INTEGER NOT NULL,
	x       REAL NOT NULL,
	y       REAL NOT NULL,
	PRIMARY KEY (metric, ts)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS state (
	k TEXT PRIMARY KEY,
	v TEXT NOT NULL
) WITHOUT ROWID;
`

const upsertHour = `
INSERT INTO hourly (metric, ts, n, sum, min, max, last, last_ts, x, y) VALUES (?,?,?,?,?,?,?,?,?,?)
ON CONFLICT (metric, ts) DO UPDATE SET
	n = n + excluded.n,
	sum = sum + excluded.sum,
	min = min(min, excluded.min),
	max = max(max, excluded.max),
	last = CASE WHEN excluded.last_ts > last_ts THEN excluded.last ELSE last END,
	last_ts = max(last_ts, excluded.last_ts),
	x = x + excluded.x,
	y = y + excluded.y`

const hour = 3600

// Store is safe for concurrent use.
type Store struct {
	db *sql.DB

	mu  sync.Mutex // serializes writers, and guards ids
	ids map[string]int64
}

// Open opens or creates the database at path.
func Open(path string) (*Store, error) {
	q := url.Values{"_pragma": {"journal_mode(WAL)", "synchronous(NORMAL)", "busy_timeout(10000)", "temp_store(MEMORY)"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	s := &Store{db: db, ids: map[string]int64{}}
	r, err := db.Query("SELECT id, key FROM metric")
	if err != nil {
		db.Close()
		return nil, err
	}
	defer r.Close()
	for r.Next() {
		var id int64
		var k string
		if err := r.Scan(&id, &k); err != nil {
			return nil, err
		}
		s.ids[k] = id
	}
	return s, r.Err()
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) id(key string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.ids[key]
	return id, ok
}

// ensure returns the id of key, creating it. The caller holds mu. It runs
// outside any transaction so that a rollback cannot orphan the cached id.
func (s *Store) ensure(key string) (int64, error) {
	if id, ok := s.ids[key]; ok {
		return id, nil
	}
	r, err := s.db.Exec("INSERT INTO metric (key) VALUES (?)", key)
	if err != nil {
		return 0, err
	}
	id, err := r.LastInsertId()
	if err == nil {
		s.ids[key] = id
	}
	return id, err
}

// agg accumulates samples into one bucket.
type agg struct {
	n             int64
	sum, min, max float64
	last          float64
	lastTS        int64
	x, y          float64
}

func (a *agg) add(t int64, v float64) {
	r := v * math.Pi / 180
	a.merge(agg{1, v, v, v, v, t, math.Sin(r), math.Cos(r)})
}

func (a *agg) merge(b agg) {
	if b.n == 0 {
		return
	}
	if a.n == 0 {
		*a = b
		return
	}
	a.n += b.n
	a.sum += b.sum
	a.min = math.Min(a.min, b.min)
	a.max = math.Max(a.max, b.max)
	if b.lastTS >= a.lastTS {
		a.last, a.lastTS = b.last, b.lastTS
	}
	a.x += b.x
	a.y += b.y
}

func (a agg) args(metric, ts int64) []any {
	return []any{metric, ts, a.n, a.sum, a.min, a.max, a.last, a.lastTS, a.x, a.y}
}

func direction(x, y float64) float64 {
	d := math.Atan2(x, y) * 180 / math.Pi
	if d < 0 {
		d += 360
	}
	return d
}

func floor(t, step int64) int64 { return t - ((t%step)+step)%step }

// Insert records one set of readings taken at t.
func (s *Store) Insert(t time.Time, values map[string]float64) error {
	points := make(map[string][]gateway.Point, len(values))
	for k, v := range values {
		points[k] = []gateway.Point{{T: t.Unix(), V: v}}
	}
	_, err := s.write(points)
	return err
}

// write adds raw samples, folding only the new ones into the hourly rows.
func (s *Store) write(points map[string][]gateway.Point) (added int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make(map[string]int64, len(points))
	for k := range points {
		if ids[k], err = s.ensure(k); err != nil {
			return 0, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare("INSERT OR IGNORE INTO sample (metric, ts, v) VALUES (?,?,?)")
	if err != nil {
		return 0, err
	}
	up, err := tx.Prepare(upsertHour)
	if err != nil {
		return 0, err
	}
	for k, ps := range points {
		hours := map[int64]*agg{}
		for _, p := range ps {
			if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
				continue
			}
			r, err := ins.Exec(ids[k], p.T, p.V)
			if err != nil {
				return 0, err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				continue
			}
			added++
			h := floor(p.T, hour)
			if hours[h] == nil {
				hours[h] = &agg{}
			}
			hours[h].add(p.T, p.V)
		}
		for h, a := range hours {
			if _, err := up.Exec(a.args(ids[k], h)...); err != nil {
				return 0, err
			}
		}
	}
	return added, tx.Commit()
}

// Import fills gaps from a history file logged every interval. Readings that
// are already covered are left alone, so importing a file twice is harmless.
// Hours older than horizon go straight to the hourly rows.
func (s *Store) Import(points map[string][]gateway.Point, interval time.Duration, horizon time.Time) (added int, err error) {
	split := floor(horizon.Unix(), hour) + hour
	recent := map[string][]gateway.Point{}
	old := map[string]map[int64]*agg{}
	near := int64(interval.Seconds() * 0.6)
	for k, ps := range points {
		if len(ps) == 0 {
			continue
		}
		have, err := s.times(k, ps[0].T-near, ps[len(ps)-1].T+near)
		if err != nil {
			return 0, err
		}
		for _, p := range ps {
			if p.T < split {
				if old[k] == nil {
					old[k] = map[int64]*agg{}
				}
				h := floor(p.T, hour)
				if old[k][h] == nil {
					old[k][h] = &agg{}
				}
				old[k][h].add(p.T, p.V)
				continue
			}
			i := sort.Search(len(have), func(i int) bool { return have[i] >= p.T-near })
			if i < len(have) && have[i] <= p.T+near {
				continue
			}
			recent[k] = append(recent[k], p)
		}
	}
	if added, err = s.write(recent); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := map[string]int64{}
	for k := range old {
		if ids[k], err = s.ensure(k); err != nil {
			return added, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return added, err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare("INSERT OR IGNORE INTO hourly (metric, ts, n, sum, min, max, last, last_ts, x, y) VALUES (?,?,?,?,?,?,?,?,?,?)")
	if err != nil {
		return added, err
	}
	for k, hours := range old {
		for h, a := range hours {
			r, err := ins.Exec(a.args(ids[k], h)...)
			if err != nil {
				return added, err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				added += int(a.n)
			}
		}
	}
	return added, tx.Commit()
}

func (s *Store) times(key string, from, to int64) ([]int64, error) {
	id, ok := s.id(key)
	if !ok {
		return nil, nil
	}
	r, err := s.db.Query("SELECT ts FROM sample WHERE metric=? AND ts BETWEEN ? AND ? ORDER BY ts", id, from, to)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var out []int64
	for r.Next() {
		var t int64
		if err := r.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, r.Err()
}

// Prune drops raw samples older than t, on an hour boundary. The hourly rows
// that summarize them stay.
func (s *Store) Prune(t time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int64
	for _, id := range s.ids {
		r, err := s.db.Exec("DELETE FROM sample WHERE metric=? AND ts < ?", id, floor(t.Unix(), hour))
		if err != nil {
			return total, err
		}
		n, _ := r.RowsAffected()
		total += n
	}
	return total, nil
}

// State reads a remembered value, empty if unset.
func (s *Store) State(k string) string {
	var v string
	_ = s.db.QueryRow("SELECT v FROM state WHERE k=?", k).Scan(&v)
	return v
}

// SetState remembers a value.
func (s *Store) SetState(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec("INSERT INTO state (k, v) VALUES (?,?) ON CONFLICT (k) DO UPDATE SET v=excluded.v", k, v)
	return err
}

// Span is the time covered by a metric.
type Span struct {
	First int64 `json:"first"`
	Last  int64 `json:"last"`
}

// Spans lists every metric with data, including derived ones.
func (s *Store) Spans() (map[string]Span, error) {
	s.mu.Lock()
	ids := make(map[string]int64, len(s.ids))
	for k, v := range s.ids {
		ids[k] = v
	}
	s.mu.Unlock()
	out := map[string]Span{}
	for k, id := range ids {
		var a, b sql.NullInt64
		// Two index probes; a combined MIN and MAX would scan the metric.
		err := s.db.QueryRow(`SELECT (SELECT ts FROM hourly WHERE metric=?1 ORDER BY ts LIMIT 1),
			(SELECT last_ts FROM hourly WHERE metric=?1 ORDER BY ts DESC LIMIT 1)`, id).Scan(&a, &b)
		if err != nil {
			return nil, err
		}
		if a.Valid && b.Valid {
			out[k] = Span{a.Int64, b.Int64}
		}
	}
	for _, m := range metrics.Derived() {
		if sp, ok := out[m.Source]; ok {
			out[m.Key] = sp
		}
	}
	return out, nil
}
