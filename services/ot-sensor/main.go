// ot-sensor is OpenEdge's optional passive OT sensor (docs/modules/OT_IDS.md). It
// reads the frames of a SPAN/mirror port (or pcap files), never sends a
// packet on that port, summarizes each minute of traffic — flows with the
// functions of the industrial protocols, devices, events — and ships it to
// core-api over HTTPS with its own token, through a queue on disk.
//
//	OT_SENSOR_URL=https://openedge.example.com OT_SENSOR_TOKEN=oes_… ot-sensor -i eth1
//	ot-sensor --pcap capture.pcap --once
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otsensor"
	"github.com/ralph/industrial-edge-middleware/internal/version"
)

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func main() {
	c := &otsensor.Config{Version: version.Version}
	var pcaps string
	var window string
	var maxMB int
	flag.StringVar(&c.URL, "url", env("OT_SENSOR_URL", ""), "core-api's base URL (https://…) [OT_SENSOR_URL]")
	flag.StringVar(&c.Interface, "i", env("OT_SENSOR_INTERFACE", ""), "mirror port to listen on [OT_SENSOR_INTERFACE]")
	flag.StringVar(&pcaps, "pcap", env("OT_SENSOR_PCAP", ""), "pcap/pcapng files to read, comma-separated [OT_SENSOR_PCAP]")
	flag.StringVar(&c.Dir, "pcap-dir", env("OT_SENSOR_PCAP_DIR", ""), "directory of rotating capture files [OT_SENSOR_PCAP_DIR]")
	flag.StringVar(&c.QueueDir, "queue", env("OT_SENSOR_QUEUE_DIR", "/var/lib/ot-sensor/queue"), "queue directory [OT_SENSOR_QUEUE_DIR]")
	flag.StringVar(&window, "window", env("OT_SENSOR_WINDOW", "60s"), "length of a batch [OT_SENSOR_WINDOW]")
	flag.IntVar(&maxMB, "queue-max-mb", atoi(env("OT_SENSOR_QUEUE_MAX_MB", "512")), "queue size before the oldest batches go [OT_SENSOR_QUEUE_MAX_MB]")
	flag.StringVar(&c.CAFile, "ca", env("OT_SENSOR_CA_FILE", ""), "CA certificate of core-api (beyond the system's) [OT_SENSOR_CA_FILE]")
	flag.StringVar(&c.CertFile, "cert", env("OT_SENSOR_CERT_FILE", ""), "client certificate for mutual TLS [OT_SENSOR_CERT_FILE]")
	flag.StringVar(&c.KeyFile, "key", env("OT_SENSOR_KEY_FILE", ""), "client key for mutual TLS [OT_SENSOR_KEY_FILE]")
	flag.BoolVar(&c.Once, "once", false, "read the pcap files, ship everything, exit")
	flag.DurationVar(&c.OnceTimeout, "once-timeout", 2*time.Minute, "with --once: how long to keep trying to deliver")
	flag.Parse()

	c.Token = env("OT_SENSOR_TOKEN", "")
	if f := env("OT_SENSOR_TOKEN_FILE", ""); f != "" && c.Token == "" {
		raw, err := os.ReadFile(f) //nolint:gosec // the operator's secret file
		if err != nil {
			log.Fatalf("[OT-SENSOR] token file: %v", err)
		}
		c.Token = strings.TrimSpace(string(raw))
	}
	for _, p := range strings.Split(pcaps, ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.Files = append(c.Files, p)
		}
	}
	d, err := time.ParseDuration(window)
	if err != nil || d < 10*time.Second || d > time.Hour {
		log.Fatalf("[OT-SENSOR] window %q: 10s to 1h", window)
	}
	c.Window = d
	c.QueueMax = int64(maxMB) << 20

	log.Printf("[OT-SENSOR] %s: interface %q, files %d, directory %q, window %s, core-api %s", version.Version, c.Interface, len(c.Files), c.Dir, c.Window, c.URL)
	if err := run(c); err != nil {
		fmt.Fprintln(os.Stderr, "ot-sensor:", err)
		os.Exit(1)
	}
}

func run(c *otsensor.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return otsensor.Run(ctx, c)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
