package mbus

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
)

// Header is the fixed part of a meter's answer: who it is.
type Header struct {
	ID           string `json:"id"` // eight digits, the secondary address
	Manufacturer string `json:"manufacturer"`
	ManufCode    uint16 `json:"-"`
	Version      byte   `json:"version"`
	Medium       byte   `json:"medium"`
	MediumName   string `json:"medium_name"`
	Access       byte   `json:"access"`
	Status       byte   `json:"status"`
}

// Record is one data record: a quantity, its unit, which value it is
// (instantaneous, maximum, minimum, error; storage, tariff, subunit).
type Record struct {
	Index       int         `json:"index"`
	Quantity    string      `json:"quantity"` // energy, volume, power, flow_temperature, …
	Description string      `json:"description"`
	Unit        string      `json:"unit"`
	Value       interface{} `json:"value"` // float64, or a string for dates and texts
	Function    string      `json:"function"`
	Storage     uint64      `json:"storage"`
	Tariff      uint64      `json:"tariff"`
	Subunit     uint64      `json:"subunit"`
	DataType    string      `json:"data_type"` // REAL or STRING, the tag type that holds it
}

// Telegram is a decoded RSP_UD.
type Telegram struct {
	Header      Header   `json:"header"`
	Records     []Record `json:"records"`
	MoreFollows bool     `json:"more_follows"` // DIF 0x1F: ask again (FCB toggled)
}

// mediums are the medium codes of EN 13757-3.
var mediums = map[byte]string{
	0x00: "other", 0x01: "oil", 0x02: "electricity", 0x03: "gas", 0x04: "heat (outlet)",
	0x05: "steam", 0x06: "warm water", 0x07: "water", 0x08: "heat cost allocator",
	0x09: "compressed air", 0x0A: "cooling (outlet)", 0x0B: "cooling (inlet)", 0x0C: "heat (inlet)",
	0x0D: "heat / cooling", 0x0E: "bus / system", 0x15: "hot water", 0x16: "cold water",
	0x17: "dual water", 0x18: "pressure", 0x19: "A/D converter",
}

// ParseRSPUD decodes the data of an RSP_UD long frame (CI and what follows).
func ParseRSPUD(ci byte, data []byte) (*Telegram, error) {
	t := &Telegram{}
	var rest []byte
	switch ci {
	case 0x72, 0x76: // long header
		if len(data) < 12 {
			return nil, fmt.Errorf("%w: header", ErrMalformed)
		}
		t.Header = parseHeader(data[:12])
		rest = data[12:]
	case 0x7A: // short header: access, status, signature
		if len(data) < 4 {
			return nil, fmt.Errorf("%w: header", ErrMalformed)
		}
		t.Header.Access, t.Header.Status = data[0], data[1]
		rest = data[4:]
	case 0x78: // no header
		rest = data
	default:
		return nil, fmt.Errorf("mbus: CI 0x%02x is not a variable data answer", ci)
	}
	recs, more, err := parseRecords(rest)
	t.Records, t.MoreFollows = recs, more
	return t, err
}

// ParseRecords decodes the data records of an application layer (what
// follows the header): what wireless M-Bus meters send too.
func ParseRecords(b []byte) ([]Record, error) {
	recs, _, err := parseRecords(b)
	return recs, err
}

// ManufacturerName is the three letters of a manufacturer code (EN 62056-21
// FLAG id packed in 15 bits): 0x2C2D is "KAM".
func ManufacturerName(m uint16) string {
	return string([]byte{byte(m>>10&0x1F) + 64, byte(m>>5&0x1F) + 64, byte(m&0x1F) + 64})
}

// MediumName names a medium (device type) code, "0x1b" when unknown.
func MediumName(b byte) string {
	if s, ok := mediums[b]; ok {
		return s
	}
	return fmt.Sprintf("0x%02x", b)
}

func parseHeader(h []byte) Header {
	id := fmt.Sprintf("%02x%02x%02x%02x", h[3], h[2], h[1], h[0])
	m := binary.LittleEndian.Uint16(h[4:6])
	man := string([]byte{byte(m>>10&0x1F) + 64, byte(m>>5&0x1F) + 64, byte(m&0x1F) + 64})
	medium := mediums[h[7]]
	if medium == "" {
		medium = fmt.Sprintf("0x%02x", h[7])
	}
	return Header{ID: strings.ToUpper(id), Manufacturer: man, ManufCode: m, Version: h[6], Medium: h[7],
		MediumName: medium, Access: h[8], Status: h[9]}
}

var functions = []string{"instantaneous", "maximum", "minimum", "error"}

// parseRecords reads the data records up to the end, or up to
// manufacturer specific data (DIF 0x0F / 0x1F).
func parseRecords(b []byte) ([]Record, bool, error) {
	var out []Record
	p := 0
	for p < len(b) {
		dif := b[p]
		p++
		switch dif {
		case 0x2F: // idle filler
			continue
		case 0x0F:
			return out, false, nil
		case 0x1F:
			return out, true, nil
		}
		r := Record{Index: len(out), Function: functions[dif>>4&0x03], Storage: uint64(dif >> 6 & 0x01)}
		ext, shift := dif&0x80 != 0, uint(1)
		for i := 0; ext; i++ {
			if p >= len(b) || i >= 10 {
				return out, false, fmt.Errorf("%w: record %d: DIFE", ErrMalformed, r.Index)
			}
			dife := b[p]
			p++
			r.Storage |= uint64(dife&0x0F) << shift
			r.Tariff |= uint64(dife>>4&0x03) << (2 * i)
			r.Subunit |= uint64(dife>>6&0x01) << i
			shift += 4
			ext = dife&0x80 != 0
		}
		v, n, err := parseVIB(b[p:])
		if err != nil {
			return out, false, fmt.Errorf("record %d: %w", r.Index, err)
		}
		p += n
		value, n, err := parseData(dif&0x0F, b[p:], &v)
		if err != nil {
			return out, false, fmt.Errorf("record %d: %w", r.Index, err)
		}
		p += n
		r.Quantity, r.Description, r.Unit = v.quantity, v.description, v.unit
		r.Value, r.DataType = value, "REAL"
		if _, isText := value.(string); isText {
			r.DataType = "STRING"
		}
		out = append(out, r)
	}
	return out, false, nil
}

// vib is a value information block decoded: what the number is and how to
// scale it.
type vib struct {
	quantity, description, unit string
	exp                         int     // value × 10^exp × factor, in unit
	factor                      float64 // 0 for 1
	date, datetime              bool    // type G date, type F date and time
}

// parseVIB reads VIF and VIFEs; n is the bytes taken.
func parseVIB(b []byte) (vib, int, error) {
	if len(b) == 0 {
		return vib{}, 0, fmt.Errorf("%w: no VIF", ErrMalformed)
	}
	vif := b[0]
	n := 1
	var v vib
	switch {
	case vif == 0xFD || vif == 0xFB:
		if len(b) < 2 {
			return v, 0, fmt.Errorf("%w: VIF extension", ErrMalformed)
		}
		if vif == 0xFD {
			v = vifFD(b[1] & 0x7F)
		} else {
			v = vifFB(b[1] & 0x7F)
		}
		n = 2
		vif = b[1] // its extension bit says whether more VIFEs follow
	case vif&0x7F == 0x7C: // plain text VIF: length, then characters, last first
		if len(b) < 2 || len(b) < 2+int(b[1]) {
			return v, 0, fmt.Errorf("%w: plain text VIF", ErrMalformed)
		}
		l := int(b[1])
		txt := make([]byte, l)
		for i := 0; i < l; i++ {
			txt[i] = b[2+l-1-i]
		}
		v = vib{quantity: "custom", description: string(txt), unit: string(txt)}
		n = 2 + l
	case vif&0x7F == 0x7F:
		v = vib{quantity: "manufacturer", description: "manufacturer specific"}
	case vif&0x7F == 0x7E:
		v = vib{quantity: "any", description: "any value"}
	default:
		v = vifPrimary(vif & 0x7F)
	}
	for ext := vif&0x80 != 0; ext; {
		if n >= len(b) || n > 12 {
			return v, 0, fmt.Errorf("%w: VIFE", ErrMalformed)
		}
		e := b[n]
		n++
		switch x := e & 0x7F; {
		case x >= 0x70 && x <= 0x77: // multiplicative correction 10^(nnn-6)
			v.exp += int(x&0x07) - 6
		case x == 0x7D: // multiplicative correction 1000
			v.exp += 3
		}
		ext = e&0x80 != 0
	}
	return v, n, nil
}

// vifPrimary is the primary VIF table (EN 13757-3, 6.4.2), units scaled to
// what a building's operator reads: kWh, m³, W, m³/h, °C, K, bar, h.
func vifPrimary(f byte) vib {
	n := int(f & 0x07)
	switch {
	case f <= 0x07:
		return vib{quantity: "energy", description: "Energy", unit: "kWh", exp: n - 6}
	case f <= 0x0F:
		return vib{quantity: "energy", description: "Energy", unit: "MJ", exp: n - 6}
	case f <= 0x17:
		return vib{quantity: "volume", description: "Volume", unit: "m³", exp: n - 6}
	case f <= 0x1F:
		return vib{quantity: "mass", description: "Mass", unit: "kg", exp: n - 3}
	case f <= 0x23:
		return durationVIB("on_time", "On time", f)
	case f <= 0x27:
		return durationVIB("operating_time", "Operating time", f)
	case f <= 0x2F:
		return vib{quantity: "power", description: "Power", unit: "W", exp: n - 3}
	case f <= 0x37:
		return vib{quantity: "power", description: "Power", unit: "kJ/h", exp: n - 3}
	case f <= 0x3F:
		return vib{quantity: "volume_flow", description: "Volume flow", unit: "m³/h", exp: n - 6}
	case f <= 0x47:
		return vib{quantity: "volume_flow", description: "Volume flow", unit: "m³/h", exp: n - 7, factor: 60}
	case f <= 0x4F:
		return vib{quantity: "volume_flow", description: "Volume flow", unit: "m³/h", exp: n - 9, factor: 3600}
	case f <= 0x57:
		return vib{quantity: "mass_flow", description: "Mass flow", unit: "kg/h", exp: n - 3}
	}
	return vifPrimaryHigh(f)
}

// vifPrimaryHigh is the primary table from 0x58: temperatures, pressure,
// dates and the identification entries.
func vifPrimaryHigh(f byte) vib {
	m := int(f & 0x03)
	switch {
	case f <= 0x5B:
		return vib{quantity: "flow_temperature", description: "Flow temperature", unit: "°C", exp: m - 3}
	case f <= 0x5F:
		return vib{quantity: "return_temperature", description: "Return temperature", unit: "°C", exp: m - 3}
	case f <= 0x63:
		return vib{quantity: "temperature_difference", description: "Temperature difference", unit: "K", exp: m - 3}
	case f <= 0x67:
		return vib{quantity: "external_temperature", description: "External temperature", unit: "°C", exp: m - 3}
	case f <= 0x6B:
		return vib{quantity: "pressure", description: "Pressure", unit: "bar", exp: m - 3}
	case f == 0x6C:
		return vib{quantity: "date", description: "Date", date: true}
	case f == 0x6D:
		return vib{quantity: "datetime", description: "Date and time", datetime: true}
	case f == 0x6E:
		return vib{quantity: "hca", description: "Heat cost allocator units"}
	case f <= 0x73 && f >= 0x70:
		return durationVIB("averaging_duration", "Averaging duration", f)
	case f <= 0x77 && f >= 0x74:
		return durationVIB("actuality_duration", "Actuality duration", f)
	case f == 0x78:
		return vib{quantity: "fabrication_number", description: "Fabrication number"}
	case f == 0x79:
		return vib{quantity: "enhanced_id", description: "Enhanced identification"}
	case f == 0x7A:
		return vib{quantity: "bus_address", description: "Bus address"}
	}
	return vib{quantity: "unknown", description: fmt.Sprintf("VIF 0x%02x", f)}
}

// durationVIB: nn 00 seconds, 01 minutes, 10 hours, 11 days, all in hours.
func durationVIB(q, d string, f byte) vib {
	return vib{quantity: q, description: d, unit: "h", factor: [...]float64{1.0 / 3600, 1.0 / 60, 1, 24}[f&0x03]}
}

// vifFD is the first extension table (0xFD), the entries meters use.
func vifFD(f byte) vib {
	switch {
	case f >= 0x40 && f <= 0x4F:
		return vib{quantity: "voltage", description: "Voltage", unit: "V", exp: int(f&0x0F) - 9}
	case f >= 0x50 && f <= 0x5F:
		return vib{quantity: "current", description: "Current", unit: "A", exp: int(f&0x0F) - 12}
	case f == 0x08:
		return vib{quantity: "access_number", description: "Access number"}
	case f == 0x0E:
		return vib{quantity: "firmware_version", description: "Firmware version"}
	case f == 0x0F:
		return vib{quantity: "software_version", description: "Software version"}
	case f == 0x17:
		return vib{quantity: "error_flags", description: "Error flags"}
	case f == 0x3A:
		return vib{quantity: "dimensionless", description: "Dimensionless"}
	case f == 0x60:
		return vib{quantity: "reset_counter", description: "Reset counter"}
	case f == 0x61:
		return vib{quantity: "cumulation_counter", description: "Cumulation counter"}
	case f == 0x74:
		return vib{quantity: "battery_days", description: "Remaining battery life", unit: "d"}
	}
	return vib{quantity: "unknown", description: fmt.Sprintf("VIF 0xFD 0x%02x", f)}
}

// vifFB is the second extension table (0xFB): the larger units.
func vifFB(f byte) vib {
	n := int(f & 0x01)
	switch {
	case f <= 0x01:
		return vib{quantity: "energy", description: "Energy", unit: "kWh", exp: n - 1 + 3}
	case f >= 0x08 && f <= 0x09:
		return vib{quantity: "energy", description: "Energy", unit: "MJ", exp: n - 1 + 3}
	case f >= 0x10 && f <= 0x11:
		return vib{quantity: "volume", description: "Volume", unit: "m³", exp: n + 2}
	case f >= 0x18 && f <= 0x19:
		return vib{quantity: "mass", description: "Mass", unit: "kg", exp: n + 5}
	case f >= 0x28 && f <= 0x29:
		return vib{quantity: "power", description: "Power", unit: "W", exp: n - 1 + 6}
	case f >= 0x30 && f <= 0x31:
		return vib{quantity: "power", description: "Power", unit: "kJ/h", exp: n - 1 + 6}
	case f >= 0x74 && f <= 0x77:
		return vib{quantity: "temperature_limit", description: "Temperature limit", unit: "°C", exp: int(f&0x03) - 3}
	}
	return vib{quantity: "unknown", description: fmt.Sprintf("VIF 0xFB 0x%02x", f)}
}

// parseData reads the data field (DIF's low nibble) and scales it.
func parseData(field byte, b []byte, v *vib) (interface{}, int, error) {
	sizes := [16]int{0, 1, 2, 3, 4, 4, 6, 8, 0, 1, 2, 3, 4, -1, 6, 0}
	size := sizes[field]
	if field == 0x0D { // variable length: LVAR
		if len(b) < 1 {
			return nil, 0, fmt.Errorf("%w: LVAR", ErrMalformed)
		}
		l := int(b[0])
		if l > 0xBF || len(b) < 1+l {
			return nil, 0, fmt.Errorf("%w: variable length %d", ErrMalformed, l)
		}
		txt := make([]byte, l)
		for i := 0; i < l; i++ {
			txt[i] = b[l-i] // last character first
		}
		return strings.TrimSpace(string(txt)), 1 + l, nil
	}
	if len(b) < size {
		return nil, 0, fmt.Errorf("%w: data field %x wants %d bytes", ErrMalformed, field, size)
	}
	d := b[:size]
	if field == 0 {
		return nil, 0, nil
	}
	switch {
	case v.date && size == 2:
		return dateG(d), size, nil
	case v.datetime && size == 4:
		return dateF(d), size, nil
	}
	var f float64
	switch field {
	case 0x05:
		f = float64(math.Float32frombits(binary.LittleEndian.Uint32(d)))
	case 0x09, 0x0A, 0x0B, 0x0C, 0x0E:
		var err error
		if f, err = bcd(d); err != nil {
			return nil, 0, err
		}
	default:
		f = float64(signedLE(d))
	}
	if v.quantity == "fabrication_number" || v.quantity == "enhanced_id" {
		return fmt.Sprintf("%.0f", f), size, nil
	}
	f *= math.Pow(10, float64(v.exp))
	if v.factor != 0 {
		f *= v.factor
	}
	return round(f), size, nil
}

func round(f float64) float64 {
	// Twelve significant digits: the decimal the meter meant, not
	// 987.6540000000001.
	if f == 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return f
	}
	digits := 12 - int(math.Ceil(math.Log10(math.Abs(f))))
	if digits < 0 {
		digits = 0
	}
	p := math.Pow(10, float64(digits))
	return math.Round(f*p) / p
}

func signedLE(d []byte) int64 {
	var u uint64
	for i := len(d) - 1; i >= 0; i-- {
		u = u<<8 | uint64(d[i])
	}
	shift := uint(64 - 8*len(d))
	return int64(u<<shift) >> shift
}

// bcd reads little-endian packed BCD; a leading F nibble is a minus sign.
func bcd(d []byte) (float64, error) {
	var f float64
	neg := false
	for i := len(d) - 1; i >= 0; i-- {
		hi, lo := d[i]>>4, d[i]&0x0F
		if i == len(d)-1 && hi == 0x0F {
			neg, hi = true, 0
		}
		if hi > 9 || lo > 9 {
			return 0, fmt.Errorf("%w: BCD % x", ErrMalformed, d)
		}
		f = f*100 + float64(hi)*10 + float64(lo)
	}
	if neg {
		f = -f
	}
	return f, nil
}

// dateG is a type G date: "2026-12-05".
func dateG(d []byte) string {
	day, month := int(d[0]&0x1F), int(d[1]&0x0F)
	year := int(d[0]&0xE0)>>5 | int(d[1]&0xF0)>>1
	return fmt.Sprintf("%04d-%02d-%02d", 2000+year, month, day)
}

// dateF is a type F date and time: "2026-12-05T14:30".
func dateF(d []byte) string {
	if d[0]&0x80 != 0 {
		return "invalid"
	}
	minute, hour := int(d[0]&0x3F), int(d[1]&0x1F)
	day, month := int(d[2]&0x1F), int(d[3]&0x0F)
	year := int(d[2]&0xE0)>>5 | int(d[3]&0xF0)>>1
	t := time.Date(2000+year, time.Month(month), day, hour, minute, 0, 0, time.UTC)
	return t.Format("2006-01-02T15:04")
}
