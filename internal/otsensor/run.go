package otsensor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"
)

// Config is the sensor's configuration (services/ot-sensor reads it from
// the environment and flags).
type Config struct {
	URL       string
	Token     string
	Interface string   // live capture on a mirror port (Linux, AF_PACKET, receive only)
	Files     []string // pcap or pcapng files read once
	Dir       string   // a directory of rotating capture files
	QueueDir  string
	QueueMax  int64
	Window    time.Duration
	CAFile    string
	CertFile  string
	KeyFile   string
	Version   string
	// Once: read the files, ship everything, exit.
	Once        bool
	OnceTimeout time.Duration
}

// packetSource is a reader of frames.
type packetSource interface {
	ReadPacketData() ([]byte, gopacket.CaptureInfo, error)
}

// Run is the sensor: read, summarize, queue, ship.
//
//nolint:gocyclo // the three sources and the once mode
func Run(ctx context.Context, c *Config) error {
	if c.URL == "" || c.Token == "" {
		return errors.New("the core-api URL and the sensor's token are required")
	}
	if !strings.HasPrefix(c.URL, "https://") && os.Getenv("OT_SENSOR_ALLOW_HTTP") != "1" {
		return errors.New("the core-api URL must be https:// (OT_SENSOR_ALLOW_HTTP=1 for a test bench only)")
	}
	if c.Interface == "" && len(c.Files) == 0 && c.Dir == "" {
		return errors.New("nothing to read: an interface, pcap files or a directory of pcap files")
	}
	q, err := NewQueue(c.QueueDir, c.QueueMax)
	if err != nil {
		return err
	}
	tlsc, err := TLSConfig(c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		return err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsc
	sh := &Shipper{URL: c.URL, Token: c.Token, Version: c.Version, Queue: q, Client: &http.Client{Timeout: 60 * time.Second, Transport: tr}}
	agg := NewAggregator(c.Window, c.Version)
	kick := make(chan struct{}, 1)
	put := func() {
		if agg.Empty() {
			return
		}
		b := agg.Flush(time.Now())
		if c.Interface != "" {
			b.Stats.Interfaces = []string{c.Interface}
		}
		if err := q.Put(b); err != nil {
			log.Printf("[OT-SENSOR] queue: %v", err)
		}
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	feed := func(src packetSource) error {
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			data, ci, err := src.ReadPacketData()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if agg.Due(ci.Timestamp) {
				put()
			}
			agg.Packet(data, ci.Timestamp)
		}
	}

	if c.Once {
		for _, f := range c.Files {
			if err := readFile(f, feed); err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
		}
		put()
		deadline := time.Now().Add(c.OnceTimeout)
		if c.OnceTimeout <= 0 {
			deadline = time.Now().Add(2 * time.Minute)
		}
		for {
			err := sh.Drain(ctx)
			if err == nil {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("%d batches not delivered: %w", q.Len(), err)
			}
			time.Sleep(2 * time.Second)
		}
	}

	go sh.Run(ctx, kick)
	// Live traffic flushes on the clock too: a quiet window still says the
	// sensor is alive.
	go func() {
		t := time.NewTicker(c.Window)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if c.Interface != "" || c.Dir != "" {
					agg.Beat(time.Now())
					put()
				}
			}
		}
	}()
	for _, f := range c.Files {
		if err := readFile(f, feed); err != nil {
			log.Printf("[OT-SENSOR] %s: %v", f, err)
		}
	}
	errc := make(chan error, 2)
	if c.Interface != "" {
		go func() { errc <- capture(ctx, c.Interface, feed, agg) }()
	}
	if c.Dir != "" {
		go func() { errc <- watchDir(ctx, c, feed, put) }()
	}
	if c.Interface == "" && c.Dir == "" {
		put()
		<-ctx.Done()
		return nil
	}
	select {
	case <-ctx.Done():
		put()
		return nil
	case err := <-errc:
		put()
		return err
	}
}

// readFile reads a pcap or pcapng file (Ethernet frames).
func readFile(name string, feed func(packetSource) error) error {
	f, err := os.Open(name) //nolint:gosec // the operator's capture file
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReaderSize(f, 1<<20)
	magic, err := br.Peek(4)
	if err != nil {
		return err
	}
	if string(magic) == "\x0a\x0d\x0d\x0a" {
		r, err := pcapgo.NewNgReader(br, pcapgo.DefaultNgReaderOptions)
		if err != nil {
			return err
		}
		if r.LinkType() != layers.LinkTypeEthernet {
			return fmt.Errorf("link type %s: only Ethernet captures are read", r.LinkType())
		}
		return feed(r)
	}
	r, err := pcapgo.NewReader(br)
	if err != nil {
		return err
	}
	if r.LinkType() != layers.LinkTypeEthernet {
		return fmt.Errorf("link type %s: only Ethernet captures are read", r.LinkType())
	}
	return feed(r)
}

// watchDir reads the capture files a rotating capture (tcpdump -G/-C,
// dumpcap ring buffer) writes, once each has not changed for 30 seconds,
// in name order. What was read is remembered in the queue's directory.
func watchDir(ctx context.Context, c *Config, feed func(packetSource) error, put func()) error {
	state := filepath.Join(c.QueueDir, "processed.txt")
	done := map[string]bool{}
	if raw, err := os.ReadFile(state); err == nil { //nolint:gosec // the sensor's own file
		for _, l := range strings.Split(string(raw), "\n") {
			if l != "" {
				done[l] = true
			}
		}
	}
	for {
		ents, err := os.ReadDir(c.Dir)
		if err != nil {
			return err
		}
		names := []string{}
		for _, e := range ents {
			n := e.Name()
			if e.IsDir() || !(strings.HasSuffix(n, ".pcap") || strings.HasSuffix(n, ".pcapng") || strings.HasSuffix(n, ".cap") || strings.Contains(n, ".pcap")) {
				continue
			}
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			st, err := os.Stat(filepath.Join(c.Dir, n))
			if err != nil {
				continue
			}
			key := fmt.Sprintf("%s|%d|%d", n, st.Size(), st.ModTime().Unix())
			if done[key] || time.Since(st.ModTime()) < 30*time.Second {
				continue
			}
			if err := readFile(filepath.Join(c.Dir, n), feed); err != nil {
				log.Printf("[OT-SENSOR] %s: %v", n, err)
			}
			put()
			done[key] = true
			if f, err := os.OpenFile(state, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640); err == nil { //nolint:gosec // the sensor's own file
				_, _ = f.WriteString(key + "\n")
				_ = f.Close()
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(10 * time.Second):
		}
	}
}
