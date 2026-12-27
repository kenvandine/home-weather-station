// Command fake-gateway pretends to be a GW3000, for trying the app without one.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"
	_ "time/tzdata"

	"github.com/kenvandine/home-weather-station/internal/fakegw"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8180", "address of the JSON API")
	files := flag.String("files", "127.0.0.1:8181", "address of the SD card files")
	zone := flag.String("timezone", "America/New_York", "time zone of the pretend station")
	months := flag.Int("months", 14, "months of history on the SD card")
	flag.Parse()
	loc, err := time.LoadLocation(*zone)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	g := &fakegw.Gateway{Loc: loc, Since: time.Now().AddDate(0, -*months, 0), Now: time.Now}
	go func() {
		fmt.Fprintln(os.Stderr, http.ListenAndServe(*files, g.Files()))
		os.Exit(1)
	}()
	fmt.Fprintln(os.Stderr, "pretending to be a GW3000 on", *addr)
	fmt.Fprintln(os.Stderr, http.ListenAndServe(*addr, g))
	os.Exit(1)
}
