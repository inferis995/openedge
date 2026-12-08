// pcapgen writes the traffic the acceptance run feeds the passive OT sensor
// (test/acceptance/ot_ids_risk.sh), built with gopacket: no capture from
// elsewhere.
//
//	pcapgen -mode learn -o learn.pcap     the usual traffic of a cell
//	pcapgen -mode attack -o attack.pcap   the same, plus an EWS stopping the PLC and a scan
package main

import (
	"bytes"
	"flag"
	"log"
	"os"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otsensor"
)

func main() {
	mode := flag.String("mode", "learn", "learn or attack")
	out := flag.String("o", "capture.pcap", "output file")
	flag.Parse()
	s := otsensor.NewSynth(time.Now().Add(-30 * time.Second))
	// The SCADA reads and writes the PLC over Modbus; the HMI reads it over S7.
	s.Session("10.20.0.30", "10.20.0.10", 502, otsensor.ModbusRequest(1, 3, 0, 0, 0, 8), otsensor.ModbusRequest(1, 6, 0, 1, 0, 42))
	s.Session("10.20.0.20", "10.20.0.10", 102, otsensor.S7Job(0x04, 0x01, 0x12, 0x0A, 0x10, 0x02, 0, 1, 0, 1, 0x84, 0, 0, 0))
	s.DHCPRequest("10.20.0.20", "hmi-cella", "Siemens HMI")
	s.LLDP("10.20.0.2", "sw-cella", "SCALANCE X208")
	if *mode == "attack" {
		// An engineering station never seen stops the PLC; a laptop scans.
		s.Session("10.20.0.40", "10.20.0.10", 102, otsensor.S7Job(0x29, 0, 0, 0, 0, 0, 0x09, 'P', '_', 'P', 'R', 'O', 'G', 'R', 'A', 'M'))
		for p := 1; p <= 25; p++ {
			s.Refused("10.20.0.66", "10.20.0.10", uint16(1000+p))
		}
	}
	var b bytes.Buffer
	if err := s.WritePcap(&b); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, b.Bytes(), 0o600); err != nil {
		log.Fatal(err)
	}
}
