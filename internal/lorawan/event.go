package lorawan

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Event is what a network server says of a device.
type Event struct {
	Device string // its name on ChirpStack, its ID on The Things Stack
	EUI    string
	At     time.Time // when the network server received it; zero when it does not say
	// Alive: the device has just transmitted.
	Alive bool
	// Problem is what the network server says went wrong.
	Problem string
	Uplink  *Uplink
	// Radio are the fields of an address after the @. The value of one the
	// device says it cannot give is an error.
	Radio map[string]interface{}
}

// Uplink is a message of a device.
type Uplink struct {
	// Session is the device's address in the network: a device that joins
	// again gets another, and its counter restarts.
	Session string
	Counter uint32
	Port    int
	Size    int // bytes of the payload
	// Decoded is what the codec on the network server made of the payload, nil
	// when there is none or it failed.
	Decoded map[string]interface{}
	// Simulated: somebody sent it from the network server's console.
	Simulated bool
}

// Parse reads a message of the topics of Topics. It is nil, without an error,
// for one that says nothing about a device's values or state.
func (c *Config) Parse(topic string, payload []byte) (*Event, error) {
	kind := topic[strings.LastIndexByte(topic, '/')+1:]
	parse := parseTheThingsStack
	if c.Server == ChirpStack {
		parse = parseChirpStack
	}
	e, err := parse(kind, topic, payload)
	if err == nil && e != nil && e.Device == "" && e.EUI == "" {
		err = errors.New("it does not name a device")
	}
	if err != nil {
		return nil, fmt.Errorf("a message on %s that is not one of %s was ignored: %w", topic, c.Server, err)
	}
	return e, nil
}

// decode reads JSON keeping the numbers as they are written: a counter of 16
// digits does not fit a float64.
func decode(payload []byte, to interface{}) error {
	d := json.NewDecoder(bytes.NewReader(payload))
	d.UseNumber()
	return d.Decode(to)
}

// reception is how one gateway received an uplink.
type reception struct {
	gateway   string
	rssi, snr float64
}

// radioOf puts together the receptions of an uplink: the signal is that of the
// gateway that heard it best.
func radioOf(u *Uplink, payload []byte, all []reception) map[string]interface{} {
	r := map[string]interface{}{"f_cnt": u.Counter, "f_port": u.Port, "payload": hex.EncodeToString(payload)}
	if len(all) == 0 {
		return r
	}
	best, gateways := all[0], map[string]bool{}
	for _, x := range all {
		gateways[x.gateway] = true
		if x.rssi > best.rssi || (x.rssi == best.rssi && x.snr > best.snr) {
			best = x
		}
	}
	r["rssi"], r["snr"], r["gateways"] = best.rssi, best.snr, len(gateways)
	return r
}

// chirpStackEvent is any event of ChirpStack 4 or, where they differ, 3
// (encoding/json does not tell devEui from devEUI).
type chirpStackEvent struct {
	DeviceInfo  struct{ DeviceName string }
	DeviceName  string // 3
	DevAddr     string
	Time        time.Time
	PublishedAt time.Time // 3

	FCnt       uint32
	FPort      int
	Data       []byte
	Object     map[string]interface{}
	ObjectJSON string // 3
	RxInfo     []struct {
		GatewayID string
		RSSI      float64
		SNR       float64
		LoRaSNR   float64 // 3
	}

	Margin                  int
	BatteryLevel            float64
	BatteryLevelUnavailable bool
	ExternalPowerSource     bool

	Acknowledged bool

	Level, Code, Description string
	Type, Error              string // 3
}

func parseChirpStack(kind, topic string, payload []byte) (*Event, error) {
	switch kind {
	case "up", "status", "join", "ack", "log", "error":
	default:
		return nil, nil
	}
	var m chirpStackEvent
	if err := decode(payload, &m); err != nil {
		return nil, err
	}
	e := &Event{Device: m.DeviceInfo.DeviceName, At: m.Time, Alive: true}
	// application/<id>/device/<DevEUI>/event/<kind>: in the message version 3
	// writes the DevEUI in base64.
	if parts := strings.Split(topic, "/"); len(parts) == 6 {
		e.EUI = strings.ToLower(parts[3])
	}
	if e.Device == "" {
		e.Device = m.DeviceName
	}
	if e.At.IsZero() {
		e.At = m.PublishedAt
	}
	switch kind {
	case "up":
		e.Uplink = &Uplink{Session: m.DevAddr, Counter: m.FCnt, Port: m.FPort, Size: len(m.Data), Decoded: m.Object}
		if m.ObjectJSON != "" {
			if err := decode([]byte(m.ObjectJSON), &e.Uplink.Decoded); err != nil {
				return nil, fmt.Errorf("objectJSON: %w", err)
			}
		}
		all := make([]reception, len(m.RxInfo))
		for i, r := range m.RxInfo {
			all[i] = reception{r.GatewayID, r.RSSI, r.SNR + r.LoRaSNR}
		}
		e.Radio = radioOf(e.Uplink, m.Data, all)
	case "status":
		e.Radio = map[string]interface{}{"margin": m.Margin, "battery": m.BatteryLevel}
		if m.ExternalPowerSource {
			e.Radio["battery"] = errors.New("the device has an external power supply")
		} else if m.BatteryLevelUnavailable {
			e.Radio["battery"] = errors.New("the device cannot measure its battery")
		}
	case "ack":
		if e.Alive = m.Acknowledged; !e.Alive {
			e.Problem = "the device did not acknowledge a downlink"
		}
	case "log", "error":
		// What went wrong may be that the frame was not the device's.
		if e.Alive = false; m.Level != "INFO" {
			e.Problem = strings.TrimSpace(m.Code + m.Type + ": " + m.Description + m.Error)
		}
	}
	return e, nil
}

func parseTheThingsStack(kind, _ string, payload []byte) (*Event, error) {
	var m struct {
		IDs struct {
			Device  string `json:"device_id"`
			EUI     string `json:"dev_eui"`
			Address string `json:"dev_addr"`
		} `json:"end_device_ids"`
		ReceivedAt time.Time `json:"received_at"`
		Simulated  bool      `json:"simulated"`
		Uplink     struct {
			ReceivedAt time.Time              `json:"received_at"`
			FPort      int                    `json:"f_port"`
			FCnt       uint32                 `json:"f_cnt"`
			Payload    []byte                 `json:"frm_payload"`
			Decoded    map[string]interface{} `json:"decoded_payload"`
			Metadata   []struct {
				Gateway struct {
					ID string `json:"gateway_id"`
				} `json:"gateway_ids"`
				RSSI float64 `json:"rssi"`
				SNR  float64 `json:"snr"`
			} `json:"rx_metadata"`
			Battery *struct {
				Value *float64 `json:"value"`
			} `json:"last_battery_percentage"`
		} `json:"uplink_message"`
		Failed struct {
			Error struct {
				Message string `json:"message_format"`
			} `json:"error"`
		} `json:"downlink_failed"`
	}
	if err := decode(payload, &m); err != nil {
		return nil, err
	}
	e := &Event{Device: m.IDs.Device, EUI: strings.ToLower(m.IDs.EUI), At: m.ReceivedAt, Alive: true}
	switch kind {
	case "up":
		u := &m.Uplink
		// The first time is the application server's, which can be late.
		if !u.ReceivedAt.IsZero() {
			e.At = u.ReceivedAt
		}
		e.Uplink = &Uplink{Session: m.IDs.Address, Counter: u.FCnt, Port: u.FPort, Size: len(u.Payload), Decoded: u.Decoded, Simulated: m.Simulated}
		all := make([]reception, len(u.Metadata))
		for i, r := range u.Metadata {
			all[i] = reception{r.Gateway.ID, r.RSSI, r.SNR}
		}
		e.Radio = radioOf(e.Uplink, u.Payload, all)
		if u.Battery != nil {
			if e.Radio["battery"] = errors.New("the device does not say the level of its battery"); u.Battery.Value != nil {
				e.Radio["battery"] = *u.Battery.Value
			}
		}
	case "nack":
		e.Problem = "the device did not acknowledge a downlink"
	case "failed":
		e.Alive, e.Problem = false, "a downlink was not sent: "+m.Failed.Error.Message
	}
	return e, nil
}
