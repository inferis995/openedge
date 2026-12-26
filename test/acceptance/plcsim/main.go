// Command plcsim is three PLCs in one process for the write acceptance run
// (test/acceptance/run.sh): a Modbus TCP server (simonvetter/modbus), an
// OPC UA server (gopcua's own) with None and Basic256Sha256 endpoints, and an
// S7 server (internal/s7/s7sim) that is as strict as a controller. GET /state on the
// HTTP port returns what each holds, so the run can check that a value
// written through the API actually reached the device.
//
// The Modbus and OPC UA servers are independent implementations of their
// protocols; the S7 one is ours, compared with the Snap7 server.
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"github.com/simonvetter/modbus"

	opcuaclient "github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/s7/s7sim"
)

type memory struct {
	mu       sync.Mutex
	holding  [256]uint16
	coils    [256]bool
	opcNodes map[string]*server.Node
	refuseSP bool
}

// The reactor of the batch acceptance (docs/modules/BATCH.md): a temperature setpoint
// (holding register 120, 40121), an agitator speed (121, 40122), a heating
// command (122, 40123), the temperature (123, 40124) and a done flag (124,
// 40125). With the heating on the temperature rises 2 degrees every 100 ms up
// to the setpoint, then done is 1; off, it falls 1 degree down to 20.
const (
	unitSP    = 120
	unitSpeed = 121
	unitCmd   = 122
	unitPV    = 123
	unitDone  = 124
)

func runUnit() {
	mem.mu.Lock()
	mem.holding[unitPV] = 20
	mem.mu.Unlock()
	for range time.Tick(100 * time.Millisecond) {
		mem.mu.Lock()
		sp, pv := mem.holding[unitSP], mem.holding[unitPV]
		if mem.holding[unitCmd] == 1 {
			if pv < sp {
				pv = min(sp, pv+2)
			}
		} else if pv > 20 {
			pv--
		}
		mem.holding[unitPV] = pv
		done := uint16(0)
		if mem.holding[unitCmd] == 1 && sp > 0 && pv >= sp {
			done = 1
		}
		mem.holding[unitDone] = done
		mem.mu.Unlock()
	}
}

var mem = &memory{}

// ---- Modbus ----------------------------------------------------------------

type mbHandler struct{}

func (mbHandler) HandleCoils(req *modbus.CoilsRequest) ([]bool, error) {
	mem.mu.Lock()
	defer mem.mu.Unlock()
	if int(req.Addr)+int(req.Quantity) > len(mem.coils) {
		return nil, modbus.ErrIllegalDataAddress
	}
	if req.IsWrite {
		copy(mem.coils[req.Addr:], req.Args)
		return nil, nil
	}
	out := make([]bool, req.Quantity)
	copy(out, mem.coils[req.Addr:])
	return out, nil
}

func (mbHandler) HandleDiscreteInputs(req *modbus.DiscreteInputsRequest) ([]bool, error) {
	return make([]bool, req.Quantity), nil
}

func (mbHandler) HandleHoldingRegisters(req *modbus.HoldingRegistersRequest) ([]uint16, error) {
	mem.mu.Lock()
	defer mem.mu.Unlock()
	if int(req.Addr)+int(req.Quantity) > len(mem.holding) {
		return nil, modbus.ErrIllegalDataAddress
	}
	if req.IsWrite {
		// The reactor refuses its setpoint when told to (the batch
		// acceptance's failed download).
		if mem.refuseSP && req.Addr <= unitSP && int(req.Addr)+len(req.Args) > unitSP {
			return nil, modbus.ErrIllegalDataValue
		}
		copy(mem.holding[req.Addr:], req.Args)
		return nil, nil
	}
	out := make([]uint16, req.Quantity)
	copy(out, mem.holding[req.Addr:])
	return out, nil
}

func (mbHandler) HandleInputRegisters(req *modbus.InputRegistersRequest) ([]uint16, error) {
	return make([]uint16, req.Quantity), nil
}

// ---- main ------------------------------------------------------------------

func main() {
	mbAddr := flag.String("modbus", "127.0.0.1:15020", "Modbus TCP listen address")
	s7Addr := flag.String("s7", "127.0.0.1:11020", "S7 listen address")
	opcPort := flag.Int("opcua-port", 14840, "OPC UA port")
	httpAddr := flag.String("http", "127.0.0.1:18099", "state HTTP address")
	certDir := flag.String("cert-dir", "", "keep the OPC UA server certificate here across restarts, as a real server does (empty: a new one each start)")
	flag.Parse()

	mb, err := modbus.NewServer(&modbus.ServerConfiguration{URL: "tcp://" + *mbAddr, Timeout: time.Minute, MaxClients: 10}, mbHandler{})
	if err != nil {
		log.Fatal(err)
	}
	if serr := mb.Start(); serr != nil {
		log.Fatal(serr)
	}

	plc, err := s7sim.Listen(*s7Addr)
	if err != nil {
		log.Fatal(err)
	}
	plc.PDU, plc.Complain = 480, log.Printf
	db1 := plc.Memory(s7sim.DB, 1, 256)
	plc.Memory(s7sim.Merkers, 0, 64)
	plc.Memory(s7sim.Outputs, 0, 16)

	id, err := serverIdentity(*certDir)
	if err != nil {
		log.Fatal(err)
	}
	srv := server.New(
		server.EnableSecurity("None", ua.MessageSecurityModeNone),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
		server.EnableAuthMode(ua.UserTokenTypeUserName),
		server.EndPoint("127.0.0.1", *opcPort),
		server.PrivateKey(id.Key), server.Certificate(id.CertDER),
	)
	ns := server.NewNodeNameSpace(srv, "plcsim")
	mem.opcNodes = map[string]*server.Node{
		"Setpoint": ns.AddNewVariableStringNode("Setpoint", int32(0)),
		"Running":  ns.AddNewVariableStringNode("Running", false),
		"Flow":     ns.AddNewVariableStringNode("Flow", float64(0)),
	}
	if err := srv.Start(context.Background()); err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		mem.mu.Lock()
		plc.Lock()
		state := map[string]interface{}{
			"modbus_hr_0":       mem.holding[0],
			"modbus_hr_10_bits": mem.holding[10],
			"modbus_dint_20":    int32(uint32(mem.holding[20])<<16 | uint32(mem.holding[21])),
			"modbus_real_30":    math.Float32frombits(uint32(mem.holding[30])<<16 | uint32(mem.holding[31])),
			"modbus_coil_0":     mem.coils[0],
			"s7_db1_int_2":      int16(binary.BigEndian.Uint16(db1[2:])),
			"s7_db1_real_4":     math.Float32frombits(binary.BigEndian.Uint32(db1[4:])),
			"s7_db1_dint_8":     int32(binary.BigEndian.Uint32(db1[8:])),
			"s7_db1_bit_0_3":    db1[0]&(1<<3) != 0,
		}
		plc.Unlock()
		mem.mu.Unlock()
		opc := map[string]interface{}{}
		for name, n := range mem.opcNodes {
			opc[name] = n.Value().Value.Value()
			opc[name+"_node"] = n.ID().String()
		}
		state["opcua"] = opc
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state)
	})
	// The production line behind the Modbus PLC (the MES acceptance): a
	// piece counter (holding register 100, 40101), a scrap counter (101,
	// 40102) and the run state (102, 40103), driven by the script as the
	// machine would: POST /line?run=1, ?add=N pieces, ?scrap=M pieces (counted
	// in the total too), ?reset=1 (the PLC restarted: both counters at zero).
	http.HandleFunc("/line", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		num := func(k string) (uint16, bool) {
			v := q.Get(k)
			if v == "" {
				return 0, false
			}
			var n uint16
			if _, err := fmt.Sscan(v, &n); err != nil {
				return 0, false
			}
			return n, true
		}
		mem.mu.Lock()
		if _, ok := num("reset"); ok {
			mem.holding[100], mem.holding[101] = 0, 0
		}
		if n, ok := num("add"); ok {
			mem.holding[100] += n
		}
		if n, ok := num("scrap"); ok {
			mem.holding[100] += n
			mem.holding[101] += n
		}
		if n, ok := num("run"); ok {
			mem.holding[102] = n
		}
		state := map[string]uint16{"pieces": mem.holding[100], "scrap": mem.holding[101], "run": mem.holding[102]}
		mem.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state)
	})
	go runUnit()
	// The reactor: GET its registers; POST ?refuse=1|0 makes it refuse its
	// setpoint (or take it again), ?pv=N sets the temperature.
	http.HandleFunc("/unit", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mem.mu.Lock()
		if r.Method == http.MethodPost {
			if v := q.Get("refuse"); v != "" {
				mem.refuseSP = v == "1"
			}
			if v := q.Get("pv"); v != "" {
				var n uint16
				if _, err := fmt.Sscan(v, &n); err == nil {
					mem.holding[unitPV] = n
				}
			}
		}
		state := map[string]interface{}{"sp": mem.holding[unitSP], "speed": mem.holding[unitSpeed], "cmd": mem.holding[unitCmd],
			"pv": mem.holding[unitPV], "done": mem.holding[unitDone], "refuse": mem.refuseSP}
		mem.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state)
	})
	log.Printf("plcsim: modbus %s, s7 %s, opcua opc.tcp://127.0.0.1:%d, state http://%s/state", *mbAddr, *s7Addr, *opcPort, *httpAddr)
	hs := &http.Server{Addr: *httpAddr, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(hs.ListenAndServe())
}

// serverIdentity is the OPC UA server's certificate: kept in dir when one is
// given, so a restart presents the same one.
func serverIdentity(dir string) (*opcuaclient.Identity, error) {
	if dir != "" {
		certPEM, cerr := os.ReadFile(filepath.Join(dir, "server.crt"))
		keyPEM, kerr := os.ReadFile(filepath.Join(dir, "server.key"))
		if cerr == nil && kerr == nil {
			return opcuaclient.ParseIdentityPEM(certPEM, keyPEM)
		}
	}
	id, err := opcuaclient.GenerateIdentity("urn:openedge:plcsim", []string{"127.0.0.1", "localhost"})
	if err != nil || dir == "" {
		return id, err
	}
	if err := os.WriteFile(filepath.Join(dir, "server.crt"), id.CertPEM(), 0o600); err != nil {
		return nil, err
	}
	return id, os.WriteFile(filepath.Join(dir, "server.key"), id.KeyPEM(), 0o600)
}
