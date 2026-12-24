// Package mqtttest is a small MQTT 3.1.1 broker for tests: it can be stopped
// and started again on the same port, with or without its memory, which is
// what the tests of reconnection need. For tests only.
package mqtttest

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// Broker is the broker. Every client is accepted.
type Broker struct {
	t    testing.TB
	Host string
	Port int

	mu       sync.Mutex
	ln       net.Listener
	conns    map[*conn]bool
	retained map[string][]byte
	// subscribes counts the SUBSCRIBE requests by filter, over the broker's life.
	subscribes map[string]int
	refuse     map[string]bool
	published  []Message
}

// Message is a message a client published.
type Message struct {
	Topic    string
	Payload  string
	Retained bool
}

type conn struct {
	net.Conn
	wmu  sync.Mutex
	subs map[string]bool
}

// New reserves a port; Start opens it.
func New(t testing.TB) *Broker {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{t: t, Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port,
		conns: map[*conn]bool{}, retained: map[string][]byte{}, subscribes: map[string]int{}, refuse: map[string]bool{}}
	_ = ln.Close()
	t.Cleanup(b.Stop)
	return b
}

// Start listens (again).
func (b *Broker) Start() {
	b.t.Helper()
	var ln net.Listener
	var err error
	for i := 0; i < 50; i++ {
		if ln, err = net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP(b.Host), Port: b.Port}); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		b.t.Fatal(err)
	}
	b.mu.Lock()
	b.ln = ln
	b.mu.Unlock()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go b.serve(&conn{Conn: nc, subs: map[string]bool{}})
		}
	}()
}

// Stop closes the port and every connection. Retained messages are kept.
func (b *Broker) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ln != nil {
		_ = b.ln.Close()
		b.ln = nil
	}
	for c := range b.conns {
		_ = c.Close()
	}
	b.conns = map[*conn]bool{}
}

// Wipe forgets the retained messages: a new broker, or an empty volume.
func (b *Broker) Wipe() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.retained = map[string][]byte{}
}

// Refuse makes the broker answer no to subscriptions on filter (or stop).
func (b *Broker) Refuse(filter string, no bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refuse[filter] = no
}

// Subscribes is how many SUBSCRIBE requests named filter so far.
func (b *Broker) Subscribes(filter string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subscribes[filter]
}

// Subscribers is how many connections are subscribed to filter now.
func (b *Broker) Subscribers(filter string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for c := range b.conns {
		if c.subs[filter] {
			n++
		}
	}
	return n
}

// Published is what clients published on topic.
func (b *Broker) Published(topic string) []Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Message
	for _, m := range b.published {
		if m.Topic == topic {
			out = append(out, m)
		}
	}
	return out
}

// Retained is the retained message of a topic ("" for none).
func (b *Broker) Retained(topic string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.retained[topic])
}

// Publish sends a message to the subscribers, as another client would.
func (b *Broker) Publish(topic, payload string, retained bool) {
	b.route(topic, []byte(payload), retained)
}

func (b *Broker) route(topic string, payload []byte, retained bool) {
	b.mu.Lock()
	if retained {
		if len(payload) == 0 {
			delete(b.retained, topic)
		} else {
			b.retained[topic] = append([]byte(nil), payload...)
		}
	}
	var to []*conn
	for c := range b.conns {
		for f := range c.subs {
			if match(f, topic) {
				to = append(to, c)
				break
			}
		}
	}
	b.mu.Unlock()
	for _, c := range to {
		c.send(topic, payload, false)
	}
}

func (c *conn) send(topic string, payload []byte, retained bool) {
	p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	p.TopicName, p.Payload, p.Retain = topic, payload, retained
	c.write(p)
}

func (c *conn) write(p packets.ControlPacket) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = p.Write(c.Conn)
}

func (b *Broker) serve(c *conn) {
	defer func() {
		b.mu.Lock()
		delete(b.conns, c)
		b.mu.Unlock()
		_ = c.Close()
	}()
	for {
		cp, err := packets.ReadPacket(c.Conn)
		if err != nil {
			return
		}
		switch p := cp.(type) {
		case *packets.ConnectPacket:
			b.mu.Lock()
			if b.ln == nil {
				b.mu.Unlock()
				return
			}
			b.conns[c] = true
			b.mu.Unlock()
			c.write(packets.NewControlPacket(packets.Connack))
		case *packets.SubscribePacket:
			ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			ack.MessageID = p.MessageID
			replay := map[string][]byte{}
			b.mu.Lock()
			for i, f := range p.Topics {
				b.subscribes[f]++
				if b.refuse[f] {
					ack.ReturnCodes = append(ack.ReturnCodes, 0x80)
					continue
				}
				ack.ReturnCodes = append(ack.ReturnCodes, p.Qoss[i])
				c.subs[f] = true
				for t, v := range b.retained {
					if match(f, t) {
						replay[t] = v
					}
				}
			}
			b.mu.Unlock()
			c.write(ack)
			for t, v := range replay {
				c.send(t, v, true)
			}
		case *packets.UnsubscribePacket:
			b.mu.Lock()
			for _, f := range p.Topics {
				delete(c.subs, f)
			}
			b.mu.Unlock()
			ack := packets.NewControlPacket(packets.Unsuback).(*packets.UnsubackPacket)
			ack.MessageID = p.MessageID
			c.write(ack)
		case *packets.PublishPacket:
			if p.Qos == 1 {
				ack := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				ack.MessageID = p.MessageID
				c.write(ack)
			}
			b.mu.Lock()
			b.published = append(b.published, Message{p.TopicName, string(p.Payload), p.Retain})
			b.mu.Unlock()
			b.route(p.TopicName, p.Payload, p.Retain)
		case *packets.PingreqPacket:
			c.write(packets.NewControlPacket(packets.Pingresp))
		case *packets.DisconnectPacket:
			return
		}
	}
}

func match(filter, topic string) bool {
	f, t := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, seg := range f {
		if seg == "#" {
			return true
		}
		if i >= len(t) || (seg != "+" && seg != t[i]) {
			return false
		}
	}
	return len(f) == len(t)
}
