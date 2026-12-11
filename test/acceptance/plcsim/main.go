// Command plcsim is three PLCs in one process for the write acceptance run
// (test/acceptance/run.sh): a Modbus TCP server (simonvetter/modbus), an
// OPC UA server (gopcua's own) with None and Basic256Sha256 endpoints, and an
// S7 server speaking enough S7comm for reads and writes. GET /state on the
// HTTP port returns what each holds, so the run can check that a value
// written through the API actually reached the device.
//
// The Modbus and OPC UA servers are independent implementations of their
// protocols; the S7 one is ours, so for S7 the run proves the path and the
// byte encoding, not compatibility with a Siemens CPU.
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"github.com/simonvetter/modbus"

	opcuaclient "github.com/ralph/industrial-edge-middleware/internal/opcua"
)

type memory struct {
	mu       sync.Mutex
	holding  [256]uint16
	coils    [256]bool
	db1      [256]byte
	merker   [64]byte
	outputs  [16]byte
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

// ---- S7 --------------------------------------------------------------------

func s7Area(area byte) []byte {
	switch area {
	case 0x84:
		return mem.db1[:]
	case 0x83:
		return mem.merker[:]
	case 0x82:
		return mem.outputs[:]
	}
	return nil
}

func readFrame(c net.Conn) ([]byte, error) {
	h := make([]byte, 4)
	if _, err := io.ReadFull(c, h); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(h[2:]))
	if n < 4 || n > 8192 {
		return nil, io.ErrUnexpectedEOF
	}
	f := make([]byte, n)
	copy(f, h)
	_, err := io.ReadFull(c, f[4:])
	return f, err
}

func ackData(fn byte, data []byte) []byte {
	paramLen := 2
	total := 19 + paramLen + len(data)
	r := make([]byte, total)
	r[0] = 0x03
	binary.BigEndian.PutUint16(r[2:], uint16(total))
	r[4], r[5], r[6] = 0x02, 0xF0, 0x80
	r[7], r[8] = 0x32, 0x03
	binary.BigEndian.PutUint16(r[13:], uint16(paramLen))
	binary.BigEndian.PutUint16(r[15:], uint16(len(data)))
	r[19], r[20] = fn, 0x01
	copy(r[21:], data)
	return r
}

func serveS7(c net.Conn) {
	defer func() { _ = c.Close() }()
	if _, err := readFrame(c); err != nil { // COTP connect request
		return
	}
	_, _ = c.Write([]byte{0x03, 0x00, 0x00, 0x16, 0x11, 0xD0, 0x00, 0x01, 0x00, 0x00, 0x00,
		0xC0, 0x01, 0x0A, 0xC1, 0x02, 0x01, 0x00, 0xC2, 0x02, 0x01, 0x02})
	if _, err := readFrame(c); err != nil { // setup communication
		return
	}
	setup := make([]byte, 27)
	setup[0] = 0x03
	binary.BigEndian.PutUint16(setup[2:], 27)
	setup[4], setup[5], setup[6], setup[7], setup[8] = 0x02, 0xF0, 0x80, 0x32, 0x03
	binary.BigEndian.PutUint16(setup[25:], 480)
	_, _ = c.Write(setup)
	for {
		req, err := readFrame(c)
		if err != nil || len(req) < 31 {
			return
		}
		if req[8] == 0x07 && len(req) >= 33 { // userdata: read SZL (the identify step)
			if _, err := c.Write(szlAnswer(req)); err != nil {
				return
			}
			continue
		}
		fn, transport, area := req[17], req[22], req[27]
		bitAddr := int(req[28])<<16 | int(req[29])<<8 | int(req[30])
		mem.mu.Lock()
		buf := s7Area(area)
		var resp []byte
		switch fn {
		case 0x04: // read var
			n := map[byte]int{0x02: int(binary.BigEndian.Uint16(req[23:])), 0x04: 2, 0x06: 4, 0x08: 4}[transport]
			switch {
			case buf == nil:
				resp = ackData(fn, []byte{0x0A, 0x00, 0x00, 0x00})
			case transport == 0x01:
				bit := byte(0)
				if buf[bitAddr/8]&(1<<(bitAddr%8)) != 0 {
					bit = 1
				}
				resp = ackData(fn, []byte{0xFF, 0x03, 0x00, 0x01, bit})
			default:
				off := bitAddr / 8
				d := append([]byte{0xFF, 0x04, byte((n * 8) >> 8), byte(n * 8)}, buf[off:off+n]...)
				resp = ackData(fn, d)
			}
		case 0x05: // write var
			payload := req[35:]
			switch {
			case buf == nil:
				resp = ackData(fn, []byte{0x0A})
			case transport == 0x01:
				if payload[0]&1 == 1 {
					buf[bitAddr/8] |= 1 << (bitAddr % 8)
				} else {
					buf[bitAddr/8] &^= 1 << (bitAddr % 8)
				}
				resp = ackData(fn, []byte{0xFF})
			default:
				copy(buf[bitAddr/8:], payload)
				resp = ackData(fn, []byte{0xFF})
			}
		}
		mem.mu.Unlock()
		if resp == nil {
			return
		}
		if _, err := c.Write(resp); err != nil {
			return
		}
	}
}

// szlAnswer answers a read-SZL request as a CPU 1513-1 PN, firmware V2.9.4,
// would: 0x0011 (module identification) and 0x001C (component
// identification); any other list is "not available".
func szlAnswer(req []byte) []byte {
	id, index := binary.BigEndian.Uint16(req[29:]), binary.BigEndian.Uint16(req[31:])
	pad := func(s string, n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = ' '
		}
		copy(b, s)
		return b
	}
	var lenThdr int
	var recs [][]byte
	switch id {
	case 0x0011:
		lenThdr = 28
		rec := func(idx uint16, order string, ausbg, ausbe uint16) []byte {
			r := make([]byte, 28)
			binary.BigEndian.PutUint16(r[0:], idx)
			copy(r[2:22], pad(order, 20))
			binary.BigEndian.PutUint16(r[24:], ausbg)
			binary.BigEndian.PutUint16(r[26:], ausbe)
			return r
		}
		recs = [][]byte{rec(1, "6ES7 513-1AL02-0AB0", 0, 0), rec(6, "6ES7 513-1AL02-0AB0", 0, 1), rec(7, "", 0x5602, 0x0904)}
	case 0x001C:
		lenThdr = 34
		rec := func(idx uint16, s string) []byte {
			r := make([]byte, 34)
			binary.BigEndian.PutUint16(r[0:], idx)
			copy(r[2:], pad(s, 32))
			return r
		}
		recs = [][]byte{rec(1, "PLCSIM station"), rec(2, "PLC_1"), rec(5, "S C-PLCSIM00001"), rec(7, "CPU 1513-1 PN")}
	}
	var data []byte
	if recs == nil {
		data = []byte{0x0A, 0x00, 0x00, 0x00}
	} else {
		body := make([]byte, 8)
		binary.BigEndian.PutUint16(body[0:], id)
		binary.BigEndian.PutUint16(body[2:], index)
		binary.BigEndian.PutUint16(body[4:], uint16(lenThdr))
		binary.BigEndian.PutUint16(body[6:], uint16(len(recs)))
		for _, r := range recs {
			body = append(body, r...)
		}
		data = append([]byte{0xFF, 0x09, byte(len(body) >> 8), byte(len(body))}, body...)
	}
	params := []byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x84, 0x01, 0x01, 0x00, 0x00, 0x00, 0x00}
	total := 17 + len(params) + len(data)
	r := make([]byte, 17, total)
	r[0] = 0x03
	binary.BigEndian.PutUint16(r[2:], uint16(total))
	r[4], r[5], r[6] = 0x02, 0xF0, 0x80
	r[7], r[8] = 0x32, 0x07
	copy(r[11:13], req[11:13])
	binary.BigEndian.PutUint16(r[13:], uint16(len(params)))
	binary.BigEndian.PutUint16(r[15:], uint16(len(data)))
	r = append(r, params...)
	return append(r, data...)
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

	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", *s7Addr)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go serveS7(c)
		}
	}()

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
		state := map[string]interface{}{
			"modbus_hr_0":       mem.holding[0],
			"modbus_hr_10_bits": mem.holding[10],
			"modbus_dint_20":    int32(uint32(mem.holding[20])<<16 | uint32(mem.holding[21])),
			"modbus_real_30":    math.Float32frombits(uint32(mem.holding[30])<<16 | uint32(mem.holding[31])),
			"modbus_coil_0":     mem.coils[0],
			"s7_db1_int_2":      int16(binary.BigEndian.Uint16(mem.db1[2:])),
			"s7_db1_real_4":     math.Float32frombits(binary.BigEndian.Uint32(mem.db1[4:])),
			"s7_db1_dint_8":     int32(binary.BigEndian.Uint32(mem.db1[8:])),
			"s7_db1_bit_0_3":    mem.db1[0]&(1<<3) != 0,
		}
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
