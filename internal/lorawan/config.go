// Package lorawan is what the network servers of a LoRaWAN say on their MQTT
// broker and what they are told on it: The Things Stack (The Things Network)
// version 3, ChirpStack versions 3 and 4. The sensors speak to the network
// server, never to OpenEdge.
package lorawan

import (
	"crypto/tls"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// The network servers, as server_type names them.
const (
	TheThingsStack = "ttn_v3"
	ChirpStack     = "chirpstack"
)

// Config is how to reach an application of a network server.
type Config struct {
	Server      string
	Address     string      // of its MQTT broker, host:port
	TLS         *tls.Config // nil: the connection is not encrypted
	Username    string
	Password    string
	Application string
}

var (
	// ChirpStack 4 gives applications a UUID, ChirpStack 3 a number.
	chirpStackApplication = regexp.MustCompile(`^(\d+|[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})$`)
	theThingsApplication  = regexp.MustCompile(`^[a-z0-9-]+(@[a-z0-9-]+)?$`)
)

// ParseConfig reads a gateway's connection_config.
func ParseConfig(m map[string]interface{}) (*Config, error) {
	r := connconfig.Reader{Map: m}
	c := &Config{Server: strings.ToLower(strings.TrimSpace(r.Text("server_type"))), TLS: r.TLS()}
	c.Username, c.Password = r.Credentials()
	port := 1883
	if c.TLS != nil {
		port = 8883
	}
	c.Address = r.Address(port)
	if app := m["application_id"]; app != nil {
		c.Application = strings.TrimSpace(fmt.Sprint(app)) // a number on ChirpStack 3
	}
	switch {
	case r.Err != nil:
		return nil, r.Err
	case c.Address == "":
		return nil, errors.New("the network server's address is missing (host), as eu1.cloud.thethings.network")
	}
	switch c.Server {
	case "", TheThingsStack:
		c.Server = TheThingsStack
		if !theThingsApplication.MatchString(c.Application) {
			return nil, fmt.Errorf("application_id must be the application's ID on The Things Stack, as my-app or my-app@my-tenant, not %q", c.Application)
		}
		// Where there are tenants the topics want the application with its
		// own, which is how the user name is always written.
		if app, _, ok := strings.Cut(c.Username, "@"); ok && app == c.Application {
			c.Application = c.Username
		}
	case ChirpStack:
		if !chirpStackApplication.MatchString(c.Application) {
			return nil, fmt.Errorf("application_id must be the application's ID on ChirpStack, as 17c82e96-be03-4f38-aef3-f83d48582d97 (version 4) or 12 (version 3), not its name: %q", c.Application)
		}
	default:
		return nil, fmt.Errorf("server_type must be ttn_v3 (The Things Stack) or chirpstack, not %q", c.Server)
	}
	return c, nil
}

// URL is the address of the network server's broker.
func (c *Config) URL() string {
	scheme := "tcp"
	if c.TLS != nil {
		scheme = "ssl"
	}
	return scheme + "://" + c.Address
}

// Topics are those where the network server says what the application's devices
// do.
func (c *Config) Topics() []string {
	if c.Server == ChirpStack {
		return []string{"application/" + c.Application + "/device/+/event/+"}
	}
	device := "v3/" + c.Application + "/devices/+/"
	return []string{device + "up", device + "join", device + "down/ack", device + "down/nack", device + "down/failed"}
}
