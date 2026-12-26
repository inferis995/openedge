package lorawan

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Downlink is a message for a device, as core-api gives it to the driver on
// DownlinkTopic.
type Downlink struct {
	Device     string `json:"device_id"`
	EUI        string `json:"dev_eui"`
	Port       int    `json:"f_port"`
	PayloadHex string `json:"payload_hex"`
	Confirmed  bool   `json:"confirmed"`
}

// DownlinkTopic is where the driver of a gateway takes the downlinks.
func DownlinkTopic(gateway int) string { return fmt.Sprintf("sys/lorawan/down/%d", gateway) }

// maxPayload is the longest a LoRaWAN frame carries, at the fastest rate.
const maxPayload = 242

var (
	devEUI   = regexp.MustCompile(`^[0-9a-fA-F]{16}$`)
	deviceID = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// Payload is the message's bytes, or what is wrong with it.
func (d *Downlink) Payload() ([]byte, error) {
	if d.Port < 1 || d.Port > 223 {
		return nil, fmt.Errorf("f_port must be from 1 to 223, not %d", d.Port)
	}
	b, err := hex.DecodeString(strings.Join(strings.Fields(d.PayloadHex), ""))
	if err != nil {
		return nil, fmt.Errorf("payload_hex must be pairs of hexadecimal digits, as 01 FF: %w", err)
	}
	if len(b) == 0 || len(b) > maxPayload {
		return nil, fmt.Errorf("the payload must be from 1 to %d bytes, not %d", maxPayload, len(b))
	}
	return b, nil
}

// Downlink is the message that puts a downlink in the network server's queue.
func (c *Config) Downlink(d *Downlink) (topic string, message []byte, err error) {
	data, err := d.Payload()
	if err != nil {
		return "", nil, err
	}
	type frame struct {
		DevEUI    string `json:"devEui"`
		Confirmed bool   `json:"confirmed"`
		FPort     int    `json:"fPort"`
		Data      []byte `json:"data"`
	}
	type item struct {
		FPort     int    `json:"f_port"`
		Payload   []byte `json:"frm_payload"`
		Confirmed bool   `json:"confirmed"`
		Priority  string `json:"priority"`
	}
	var body interface{}
	if c.Server == ChirpStack {
		if !devEUI.MatchString(d.EUI) {
			return "", nil, fmt.Errorf("a downlink through ChirpStack needs the device's DevEUI, 16 hexadecimal digits, not %q", d.EUI)
		}
		eui := strings.ToLower(d.EUI)
		topic = "application/" + c.Application + "/device/" + eui + "/command/down"
		body = frame{eui, d.Confirmed, d.Port, data}
	} else {
		if !deviceID.MatchString(d.Device) {
			return "", nil, errors.New("a downlink through The Things Stack needs the device's ID")
		}
		topic = "v3/" + c.Application + "/devices/" + d.Device + "/down/push"
		body = map[string][]item{"downlinks": {{d.Port, data, d.Confirmed, "NORMAL"}}}
	}
	message, err = json.Marshal(body)
	return topic, message, err
}
