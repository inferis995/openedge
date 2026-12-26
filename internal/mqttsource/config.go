// Package mqttsource is the broker an MQTT gateway reads: its
// connection_config, for driver-mqtt and for the API that checks it.
package mqttsource

import (
	"cmp"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/decoder"
)

// Config is what a gateway's connection_config says.
type Config struct {
	// The broker the devices publish on.
	Addr               string
	TLS                *tls.Config // nil: the connection is not encrypted
	ClientID           string
	Username, Password string

	// decode reads the messages of devices that do not send plain values or
	// JSON; nil when there is none.
	Decode *decoder.Decoder
	// Where a JSON message has the time of its values and the device's own
	// judgement of them; empty when it has none.
	TimePath, QualityPath decoder.Path
	QualityGood           string

	// A message of a data logger has the readings since the last one: the alarm
	// rules judge all of them, or only the newest.
	AlarmsOnHistory bool

	WriteSuffix   string // after a tag's topic, the topic of its commands
	WriteRetained bool
}

// ParseConfig reads the connection_config of a gateway, or says what is wrong
// with it.
func ParseConfig(connection map[string]interface{}, gateway int) (Config, error) {
	r := connconfig.Reader{Map: connection}
	c := Config{TLS: r.TLS(), ClientID: strings.TrimSpace(r.Text("client_id"))}
	c.Username, c.Password = r.Credentials()
	port := 1883
	if c.TLS != nil {
		port = 8883
	}
	c.Addr = r.Address(port)
	switch {
	case c.Addr == "" && (c.TLS != nil || c.Username != "" || c.Password != ""):
		return c, errors.New("the broker's address is missing (host); to read the platform's own broker leave out username, password and tls too")
	case c.Addr == "":
		c.Addr = net.JoinHostPort(cmp.Or(os.Getenv("MQTT_HOST"), "localhost"), cmp.Or(os.Getenv("MQTT_PORT"), "1883"))
		c.Username, c.Password = os.Getenv("MQTT_USERNAME"), os.Getenv("MQTT_PASSWORD")
	case c.Password != "" && c.Username == "":
		return c, errors.New("there is a password and no username")
	}
	if c.ClientID == "" {
		c.ClientID = fmt.Sprintf("openedge-mqtt-src-%d", gateway)
	}

	c.WriteSuffix, c.WriteRetained = r.Text("write_topic_suffix"), r.Flag("write_retained")
	if connection["write_topic_suffix"] == nil {
		c.WriteSuffix = "/set"
	}
	c.AlarmsOnHistory = r.Flag("alarms_on_history")
	times, qualities := r.Text("time_path"), r.Text("quality_path")
	if r.Err != nil {
		return c, r.Err
	}
	if err := decoder.CheckAddress(c.WriteSuffix, nil); err != nil {
		return c, fmt.Errorf("write_topic_suffix: %w", err)
	}
	var err error
	if c.Decode, err = decoder.FromConfig(connection); err != nil {
		return c, err
	}
	if c.TimePath, err = decoder.ParsePath(times); err != nil {
		return c, fmt.Errorf("time_path: %w", err)
	}
	if c.QualityPath, err = decoder.ParsePath(qualities); err != nil {
		return c, fmt.Errorf("quality_path: %w", err)
	}
	if c.Decode != nil && (len(c.TimePath) > 0 || len(c.QualityPath) > 0) {
		return c, errors.New("time_path and quality_path are for plain JSON messages: with a decoder it is decode() that gives each record its time (ts)")
	}
	if good := connection["quality_good"]; good != nil {
		c.QualityGood = fmt.Sprint(good)
	} else {
		c.QualityGood = "good"
	}
	return c, nil
}
