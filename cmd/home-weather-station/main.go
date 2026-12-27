// Command home-weather-station serves a dashboard for an Ecowitt gateway.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // containers often lack zone files

	"github.com/kenvandine/home-weather-station/internal/collector"
	"github.com/kenvandine/home-weather-station/internal/config"
	"github.com/kenvandine/home-weather-station/internal/gateway"
	"github.com/kenvandine/home-weather-station/internal/metrics"
	"github.com/kenvandine/home-weather-station/internal/server"
	"github.com/kenvandine/home-weather-station/internal/store"
	"github.com/kenvandine/home-weather-station/web"
)

var version = "dev"

const usage = `usage: home-weather-station <command> [options]

commands:
  serve            collect readings and serve the dashboard
  check [address]  ask the gateway for its readings once and print them
  version          print the version

options for serve and check:
  -config FILE     settings file (JSON)
  -data DIR        where to keep the database
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	fl := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	fl.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	// Inside the snap these come from snapd.
	path := fl.String("config", inSnap("SNAP_DATA", "config.json"), "")
	data := fl.String("data", inSnap("SNAP_COMMON", ""), "")
	_ = fl.Parse(os.Args[2:])

	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(*path, *data)
	case "check":
		err = check(*path, fl.Arg(0))
	case "snap-configure":
		err = snapConfigure(*path)
	case "version", "--version":
		fmt.Println(version)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "home-weather-station:", err)
		os.Exit(1)
	}
}

func inSnap(env, name string) string {
	if d := os.Getenv(env); d != "" {
		return filepath.Join(d, name)
	}
	return ""
}

func serve(path, data string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if data == "" {
		data = "data"
	}
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(data, "weather.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	var gw *gateway.Client
	if cfg.Gateway != "" {
		gw = gateway.New(cfg.Gateway, cfg.GatewayPassword)
		if f := os.Getenv("HWS_FILES_URL"); f != "" { // the simulator's SD card port
			gw.SetFilesURL(f)
		}
	}
	col := collector.New(cfg, gw, st, log)
	srv := &http.Server{
		Addr: net.JoinHostPort(cfg.Listen, strconv.Itoa(cfg.Port)),
		Handler: (&server.Server{Name: cfg.StationName, Version: version,
			Collector: col, Store: st, Web: web.FS, Log: log}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		col.Run(ctx)
		close(done)
	}()
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("serving", "address", srv.Addr, "gateway", cfg.Gateway, "version", version)

	select {
	case err = <-failed:
		stop()
	case <-ctx.Done():
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = srv.Shutdown(c)
	}
	<-done // the last readings are saved on the way out
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

func check(path, address string) error {
	cfg := config.Default()
	if address == "" {
		var err error
		if cfg, err = config.Load(path); err != nil {
			if errors.Is(err, os.ErrPermission) {
				return errors.New("the settings are private to root; use sudo, or give the gateway's address")
			}
			return err
		}
		if cfg.Gateway == "" {
			return errors.New("no gateway is set; give its address, such as: home-weather-station check 192.168.1.50")
		}
	} else if err := cfg.Set("gateway", address); err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	gw := gateway.New(cfg.Gateway, cfg.GatewayPassword)
	v, err := gw.Object(ctx, "get_version")
	if err != nil {
		return fmt.Errorf("no answer from %s: %w", cfg.Gateway, err)
	}
	units, err := gw.Units(ctx)
	if err != nil {
		return err
	}
	live, _, err := gw.Live(ctx, units)
	if err != nil {
		return err
	}
	fmt.Printf("%v at %s, %d readings (metric units):\n", v["version"], cfg.Gateway, len(live.Values))
	ks := make([]string, 0, len(live.Values))
	for k := range live.Values {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool {
		if a, b := metrics.Rank(ks[i]), metrics.Rank(ks[j]); a != b {
			return a < b
		}
		return ks[i] < ks[j]
	})
	for _, k := range ks {
		fmt.Printf("  %-24s %.2f\n", k, live.Values[k])
	}
	for _, u := range live.Unknown {
		fmt.Printf("  not understood: %s %s = %s\n", u.Block, u.ID, u.Value)
	}
	return nil
}

// snapConfigure turns snap options into the settings file. The configure hook
// runs it, so an error here makes "snap set" refuse the change.
func snapConfigure(path string) error {
	cfg := config.Default()
	for _, k := range config.Keys {
		out, err := exec.Command("snapctl", "get", k).Output()
		if err != nil {
			return fmt.Errorf("reading option %s: %w", k, err)
		}
		if err := cfg.Set(k, strings.TrimSpace(string(out))); err != nil {
			return err
		}
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	return cfg.Save(path)
}
