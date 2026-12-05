// tvbridge-dev runs the TV bridge as a standalone local server so the web UI
// can be developed and smoke-tested without an Android device.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"dtv/internal/tvbridge"
)

func main() {
	assets := flag.String("assets", "tv-web/dist", "directory containing the TV web UI")
	port := flag.Int("port", 8787, "local port (0 picks a free port)")
	flag.Parse()

	bridge := tvbridge.New()
	if err := bridge.SetAssetDir(*assets); err != nil {
		log.Fatalf("set asset dir: %v", err)
	}
	bound, err := bridge.Start(*port)
	if err != nil {
		log.Fatalf("start bridge: %v", err)
	}
	defer func() { _ = bridge.Stop() }()

	fmt.Printf("DTV TV bridge listening on http://127.0.0.1:%d\n", bound)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals
}
