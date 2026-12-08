package otsensor

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// IngestPath is core-api's ingestion endpoint.
const IngestPath = "/api/ot-ids/ingest"

// Shipper posts the queued batches to core-api, oldest first, over HTTPS
// with the sensor's token (and its client certificate when one is set).
type Shipper struct {
	URL     string // core-api's base URL: https://openedge.example.com
	Token   string
	Version string
	Client  *http.Client
	Queue   *Queue
	// Logf logs (log.Printf by default).
	Logf func(string, ...interface{})
}

// TLSConfig is the client's TLS: the system's roots plus a CA file, and a
// client certificate for mutual TLS.
func TLSConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile) //nolint:gosec // the operator's file
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s: no certificate", caFile)
		}
		cfg.RootCAs = pool
	}
	if certFile != "" || keyFile != "" {
		c, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, err
		}
		cfg.Certificates = []tls.Certificate{c}
	}
	return cfg, nil
}

// errFatal: core-api refused the batch for good.
var errFatal = errors.New("refused")

// Send posts one queued file.
func (s *Shipper) Send(ctx context.Context, file string) error {
	body, err := os.ReadFile(file) //nolint:gosec // the queue's own file
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.URL, "/")+IngestPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("User-Agent", "openedge-ot-sensor/"+s.Version)
	resp, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	switch {
	case resp.StatusCode/100 == 2:
		return nil
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge || resp.StatusCode == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %d %s", errFatal, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	// 401/403 (token revoked, module off), 429, 5xx: wait and try again.
	return fmt.Errorf("core-api answered %d %s", resp.StatusCode, strings.TrimSpace(string(msg)))
}

// Drain sends what the queue holds; it answers when the queue is empty or
// a batch could not be sent (after which the caller waits).
func (s *Shipper) Drain(ctx context.Context) error {
	for {
		f := s.Queue.Oldest()
		if f == "" {
			return nil
		}
		err := s.Send(ctx, f)
		switch {
		case err == nil:
			s.Queue.Done(f)
		case errors.Is(err, errFatal):
			s.logf("[OT-SENSOR] batch %s refused, set aside: %v", f, err)
			s.Queue.Reject(f)
		default:
			return err
		}
	}
}

// Run drains the queue until ctx ends, backing off from 2 s to 5 min while
// core-api cannot be reached.
func (s *Shipper) Run(ctx context.Context, kick <-chan struct{}) {
	wait := 2 * time.Second
	for {
		err := s.Drain(ctx)
		if err == nil {
			wait = 2 * time.Second
		} else {
			s.logf("[OT-SENSOR] core-api: %v (retrying in %s, %d batches queued)", err, wait, s.Queue.Len())
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-kick:
			t.Stop()
		case <-t.C:
		}
		if err != nil {
			wait *= 2
			if wait > 5*time.Minute {
				wait = 5 * time.Minute
			}
		}
	}
}

func (s *Shipper) logf(f string, a ...interface{}) {
	if s.Logf != nil {
		s.Logf(f, a...)
		return
	}
	log.Printf(f, a...)
}
