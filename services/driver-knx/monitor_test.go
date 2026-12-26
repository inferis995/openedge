package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
)

func TestMonitor(t *testing.T) {
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO organizations (id, name) VALUES (81, 'Org');
		INSERT INTO sites (id, org_id, name) VALUES (81, 81, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (81, 81, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (81, 81, 'Bus', 'KNX_IP', '{"host": "10.0.0.5"}')`); err != nil {
		t.Fatal(err)
	}
	m := newMonitor(dbtest.AsDriver(t, db), 81)
	see := func(address string, apci int, v knx.Payload) {
		ga, err := knx.ParseGroupAddress(address)
		if err != nil {
			t.Fatal(err)
		}
		m.seen(&knx.Telegram{Src: 0x110A, Dst: ga, APCI: apci, Payload: v})
	}
	rows := func() (out string) {
		t.Helper()
		if err := m.flush(); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(t.Context(), `SELECT string_agg(concat_ws(' ', address, COALESCE(last_raw, '-'), small, last_service, last_source, telegrams), ', ' ORDER BY address)
			FROM knx_group_seen WHERE gateway_id = 81 AND last_seen > now() - interval '1 minute'`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	see("1/1/1", knx.APCIWrite, knx.Payload{Data: []byte{0x0C, 0x33}})
	see("1/1/1", knx.APCIRead, knx.Payload{Small: true}) // it has no value: the last one stays
	see("1/2/0", knx.APCIResponse, knx.Payload{Small: true, Bits: 1})
	see("1/3/0", knx.APCIRead, knx.Payload{Small: true})
	if got, want := rows(), "1/1/1 0c33 f read 1.1.10 2, 1/2/0 01 t response 1.1.10 1, 1/3/0 - f read 1.1.10 1"; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	see("1/2/0", knx.APCIRead, knx.Payload{Small: true})
	see("1/3/0", knx.APCIWrite, knx.Payload{Data: []byte{0xFF}})
	if got, want := rows(), "1/1/1 0c33 f read 1.1.10 2, 1/2/0 01 t read 1.1.10 2, 1/3/0 ff f write 1.1.10 2"; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}
