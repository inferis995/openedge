package tagaddr

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The names connection_config may have are those the drivers' parsers read,
// no more and no fewer.
func TestConnectionSettingsAreThoseTheDriversRead(t *testing.T) {
	parsers := map[string][]string{
		"S7": {"s7/client.go"}, "MODBUS_TCP": {"modbus/config.go"}, "OPC_UA": {"opcua/config.go"},
		"MQTT": {"mqttsource/config.go", "decoder/presets.go"}, "REDIS": {"rediskey/config.go"}, "LORAWAN": {"lorawan/config.go"},
		"BACNET_IP": {"bacnet/gatewayconfig.go"}, "KNX_IP": {"knx/gatewayconfig.go"}, "MBUS": {"mbus/config.go"},
		"WMBUS": {"wmbus/config.go"}, "SNMP": {"snmp/gatewayconfig.go"}, "ETHERNET_IP": {"enip/gatewayconfig.go"},
		"IEC_104": {"iec104/gatewayconfig.go"}, "DNP3": {"dnp3/gatewayconfig.go"},
	}
	// A name given to one of the readers, as an index, or in a table with
	// where its value goes.
	read := regexp.MustCompile(`(?:(?:Flag|Number|Text|protocol|seconds|str|text|unlessOff)\(|(?:m|cfg|connection)\[|\{)"([a-z][a-z0-9_]*)"(?:, (?:&|[0-9])|[)\],])`)
	shared := " " + tlsSettings + " host port username password network_mode " // read by connconfig and the driver manager
	for _, driver := range models.DriverTypes() {
		names := strings.Fields(connectionSettings[driver])
		if len(names) == 0 || len(parsers[driver]) == 0 {
			t.Errorf("%s has no settings, or no parser in this test", driver)
		}
		source := ""
		for _, file := range parsers[driver] {
			b, err := os.ReadFile("../" + file)
			if err != nil {
				t.Fatal(err)
			}
			source += string(b)
		}
		for _, name := range names {
			if !strings.Contains(source, `"`+name+`"`) && !strings.Contains(shared, " "+name+" ") {
				t.Errorf("%s: nobody reads %s", driver, name)
			}
		}
		for _, m := range read.FindAllStringSubmatch(source, -1) {
			if !slices.Contains(names, m[1]) {
				t.Errorf("%s reads %s, which is not among its settings", driver, m[1])
			}
		}
	}
}
