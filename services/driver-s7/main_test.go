package main

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/s7/s7sim"
)

func TestDriver(t *testing.T) {
	plc, err := s7sim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer plc.Close()
	plc.Complain = t.Errorf
	db := plc.Memory(s7sim.DB, 1, 100)
	put := func(at int, v uint32) {
		plc.Lock()
		defer plc.Unlock()
		binary.BigEndian.PutUint32(db[at:], v)
	}
	put(4, math.Float32bits(21.5))
	put(8, 13824<<16)
	plc.Memory(s7sim.Inputs, 0, 1)[0] = 1

	b := drivertest.Start(t, "s7", newProtocol, map[string]interface{}{"host": "127.0.0.1", "port": plc.Port(), "slot": 1},
		drivertest.Tag(1, "DB1.DBD4", "REAL"),
		drivertest.Tag(2, "DB1.DBW8", "INT", func(t *models.Tag) { t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = true, 27648, 10 }),
		drivertest.Tag(3, "I0.0", "BOOL"),
		drivertest.Tag(4, "DB1.DBD200", "REAL"), // beyond the end of the block
		drivertest.Tag(5, "HR100", "INT"),       // not an S7 address
	)
	b.WantState("online")
	b.Want(1, 21.5)
	b.Want(2, 5)
	b.Want(3, true)
	b.WantBad(4, nil, models.ReasonConfig)
	b.WantBad(5, nil, models.ReasonConfig)

	b.MustWrite(1, 7.25)
	if res := b.Write(2, 6912); !res.Success { // the platform sends the device's units
		t.Error(res.Message)
	}
	b.Want(2, 2.5)

	// It stops answering, and comes back.
	plc.Lock()
	plc.Mute = true
	plc.Unlock()
	b.WantBad(1, 7.25, models.ReasonComm)
	b.WantState("error")
	plc.Lock()
	plc.Mute = false
	plc.Unlock()
	put(4, math.Float32bits(8.5))
	b.Want(1, 8.5)

	// The address is corrected, and the controller replaced.
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[4].Code = "DB1.DBW8" })
	b.Want(5, 6912)
	other, err := s7sim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	binary.BigEndian.PutUint32(other.Memory(s7sim.DB, 1, 100)[4:], math.Float32bits(99.5))
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.Port() })
	b.Want(1, 99.5)
}

func TestIdentify(t *testing.T) {
	plc, err := s7sim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer plc.Close()
	b := drivertest.Start(t, "s7", newProtocol, map[string]interface{}{"host": "127.0.0.1", "port": plc.Port(), "slot": 1})
	b.WantState("online")
	ids, err := b.Identify()
	if err != nil || len(ids) != 1 {
		t.Fatalf("%+v, %v", ids, err)
	}
	if id := ids[0]; id.OrderNumber != "6ES7 513-1AL02-0AB0" || id.Firmware != "V2.9.4" || id.Serial != "S C-PLCSIM00001" {
		t.Errorf("%+v", id)
	}
}
