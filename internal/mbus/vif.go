package mbus

import "fmt"

// vib is what a record's value information block says: what the number is, in
// which unit, and how to get there from the raw one.
type vib struct {
	quantity, description, unit string
	exp                         int    // value × 10^exp × mul / div
	mul, div                    int64  // 0 is 1
	unsigned                    bool   // a counter, a version, flags: never a negative number
	digits                      bool   // an identification: its digits, not a number
	moment                      bool   // a date, a time, or both
	missing                     string // why there is no value
}

// vifRange is a run of codes that differ by a power of ten, or by the unit of
// a duration.
type vifRange struct {
	first, last byte
	vib
	period int // the unit of a duration at first: an index in periods
}

// periods are the units of the durations, in hours up to the days.
var periods = [...]vib{{}, {unit: "h", div: 3600}, {unit: "h", div: 60}, {unit: "h"}, {unit: "h", mul: 24}, {unit: "months"}, {unit: "years"}}

const (
	seconds = iota + 1
	minutes
	hours
)

// find looks a code up; name is how a code nobody knows is called.
func find(table []vifRange, code byte, name string) vib {
	for i := range table {
		e := &table[i]
		if code < e.first || code > e.last {
			continue
		}
		v, n := e.vib, int(code-e.first)
		if e.period > 0 {
			v.lasting(e.period + n)
			return v
		}
		v.exp += n
		return v
	}
	return vib{quantity: "unknown", description: fmt.Sprintf("%s %02X", name, code)}
}

// lasting makes a duration of a quantity.
func (v *vib) lasting(period int) {
	p := &periods[period]
	v.unit, v.exp, v.mul, v.div = p.unit, 0, p.mul, p.div
}

// primary is the VIF table (EN 13757-3, table 10), in the units an operator
// reads: kWh, m³, W, m³/h, °C.
var primary = []vifRange{
	{first: 0x00, last: 0x07, vib: vib{quantity: "energy", description: "Energy", unit: "kWh", exp: -6}},
	{first: 0x08, last: 0x0F, vib: vib{quantity: "energy", description: "Energy", unit: "MJ", exp: -6}},
	{first: 0x10, last: 0x17, vib: vib{quantity: "volume", description: "Volume", unit: "m³", exp: -6}},
	{first: 0x18, last: 0x1F, vib: vib{quantity: "mass", description: "Mass", unit: "kg", exp: -3}},
	{first: 0x20, last: 0x23, vib: vib{quantity: "on_time", description: "On time"}, period: seconds},
	{first: 0x24, last: 0x27, vib: vib{quantity: "operating_time", description: "Operating time"}, period: seconds},
	{first: 0x28, last: 0x2F, vib: vib{quantity: "power", description: "Power", unit: "W", exp: -3}},
	{first: 0x30, last: 0x37, vib: vib{quantity: "power", description: "Power", unit: "kJ/h", exp: -3}},
	{first: 0x38, last: 0x3F, vib: vib{quantity: "volume_flow", description: "Volume flow", unit: "m³/h", exp: -6}},
	{first: 0x40, last: 0x47, vib: vib{quantity: "volume_flow", description: "Volume flow", unit: "m³/h", exp: -7, mul: 60}},
	{first: 0x48, last: 0x4F, vib: vib{quantity: "volume_flow", description: "Volume flow", unit: "m³/h", exp: -9, mul: 3600}},
	{first: 0x50, last: 0x57, vib: vib{quantity: "mass_flow", description: "Mass flow", unit: "kg/h", exp: -3}},
	{first: 0x58, last: 0x5B, vib: vib{quantity: "flow_temperature", description: "Flow temperature", unit: "°C", exp: -3}},
	{first: 0x5C, last: 0x5F, vib: vib{quantity: "return_temperature", description: "Return temperature", unit: "°C", exp: -3}},
	{first: 0x60, last: 0x63, vib: vib{quantity: "temperature_difference", description: "Temperature difference", unit: "K", exp: -3}},
	{first: 0x64, last: 0x67, vib: vib{quantity: "external_temperature", description: "External temperature", unit: "°C", exp: -3}},
	{first: 0x68, last: 0x6B, vib: vib{quantity: "pressure", description: "Pressure", unit: "bar", exp: -3}},
	{first: 0x6C, last: 0x6C, vib: vib{quantity: "date", description: "Date", moment: true}},
	{first: 0x6D, last: 0x6D, vib: vib{quantity: "datetime", description: "Date and time", moment: true}},
	{first: 0x6E, last: 0x6E, vib: vib{quantity: "hca", description: "Heat cost allocator units"}},
	{first: 0x70, last: 0x73, vib: vib{quantity: "averaging_duration", description: "Averaging duration"}, period: seconds},
	{first: 0x74, last: 0x77, vib: vib{quantity: "actuality_duration", description: "Actuality duration"}, period: seconds},
	{first: 0x78, last: 0x78, vib: vib{quantity: "fabrication_number", description: "Fabrication number", digits: true}},
	{first: 0x79, last: 0x79, vib: vib{quantity: "enhanced_id", description: "Identification", digits: true}},
	{first: 0x7A, last: 0x7A, vib: vib{quantity: "bus_address", description: "Bus address", unsigned: true}},
	{first: 0x7E, last: 0x7E, vib: vib{quantity: "any", description: "Any value"}},
}

// extended is the table behind 0xFD (table 14).
var extended = []vifRange{
	{first: 0x00, last: 0x03, vib: vib{quantity: "credit", description: "Credit", exp: -3}},
	{first: 0x04, last: 0x07, vib: vib{quantity: "debit", description: "Debit", exp: -3}},
	flat(0x08, "access_number", "Access number"),
	flat(0x09, "device_type", "Device type"),
	flat(0x0A, "manufacturer_code", "Manufacturer"),
	flat(0x0B, "parameter_set", "Parameter set"),
	flat(0x0C, "model", "Model / version"),
	flat(0x0D, "hardware_version", "Hardware version"),
	flat(0x0E, "firmware_version", "Firmware version"),
	flat(0x0F, "software_version", "Software version"),
	flat(0x10, "customer_location", "Customer location"),
	flat(0x11, "customer", "Customer"),
	flat(0x17, "error_flags", "Error flags"),
	flat(0x18, "error_mask", "Error mask"),
	flat(0x1A, "digital_output", "Digital output"),
	flat(0x1B, "digital_input", "Digital input"),
	flat(0x1C, "baud_rate", "Baud rate"),
	flat(0x1D, "response_delay", "Response delay (bit times)"),
	flat(0x1E, "retry", "Retries"),
	flat(0x1F, "remote_control", "Remote control"),
	flat(0x20, "first_storage", "First storage number"),
	flat(0x21, "last_storage", "Last storage number"),
	flat(0x22, "storage_size", "Size of the storage block"),
	{first: 0x24, last: 0x29, vib: vib{quantity: "storage_interval", description: "Storage interval"}, period: seconds},
	flat(0x2A, "operator_data", "Operator data"),
	flat(0x2B, "second", "Second of the time point"),
	{first: 0x2C, last: 0x2F, vib: vib{quantity: "since_readout", description: "Duration since last readout"}, period: seconds},
	{first: 0x30, last: 0x30, vib: vib{quantity: "tariff_start", description: "Start of tariff", moment: true}},
	{first: 0x31, last: 0x33, vib: vib{quantity: "tariff_duration", description: "Duration of tariff"}, period: minutes},
	{first: 0x34, last: 0x39, vib: vib{quantity: "tariff_period", description: "Period of tariff"}, period: seconds},
	{first: 0x3A, last: 0x3A, vib: vib{quantity: "dimensionless", description: "Dimensionless"}},
	{first: 0x3C, last: 0x3F, vib: vib{quantity: "transmission_period", description: "Period of transmissions"}, period: seconds},
	{first: 0x40, last: 0x4F, vib: vib{quantity: "voltage", description: "Voltage", unit: "V", exp: -9}},
	{first: 0x50, last: 0x5F, vib: vib{quantity: "current", description: "Current", unit: "A", exp: -12}},
	flat(0x60, "reset_counter", "Reset counter"),
	flat(0x61, "cumulation_counter", "Cumulation counter"),
	flat(0x62, "control_signal", "Control signal"),
	flat(0x63, "day_of_week", "Day of week"),
	flat(0x64, "week_number", "Week number"),
	flat(0x65, "day_change", "Time point of day change"),
	flat(0x66, "parameter_activation", "State of parameter activation"),
	flat(0x67, "supplier_information", "Supplier information"),
	{first: 0x68, last: 0x6B, vib: vib{quantity: "since_cumulation", description: "Duration since last cumulation"}, period: hours},
	{first: 0x6C, last: 0x6F, vib: vib{quantity: "battery_time", description: "Operating time of the battery"}, period: hours},
	{first: 0x70, last: 0x70, vib: vib{quantity: "battery_change", description: "Battery change", moment: true}},
	{first: 0x71, last: 0x71, vib: vib{quantity: "rf_level", description: "RF level", unit: "dBm"}},
	{first: 0x74, last: 0x74, vib: vib{quantity: "battery_days", description: "Remaining battery life", unit: "d"}},
	flat(0x75, "stops", "Times the meter was stopped"),
}

func flat(code byte, quantity, description string) vifRange {
	return vifRange{first: code, last: code, vib: vib{quantity: quantity, description: description, unsigned: true}}
}

// large is the table behind 0xFB (table 12), with the American units of its
// first edition.
var large = []vifRange{
	{first: 0x00, last: 0x01, vib: vib{quantity: "energy", description: "Energy", unit: "kWh", exp: 2}},
	{first: 0x02, last: 0x03, vib: vib{quantity: "reactive_energy", description: "Reactive energy", unit: "kvarh"}},
	{first: 0x04, last: 0x05, vib: vib{quantity: "apparent_energy", description: "Apparent energy", unit: "kVAh"}},
	{first: 0x08, last: 0x09, vib: vib{quantity: "energy", description: "Energy", unit: "MJ", exp: 2}},
	{first: 0x0C, last: 0x0F, vib: vib{quantity: "energy", description: "Energy", unit: "Mcal", exp: -1}},
	{first: 0x10, last: 0x11, vib: vib{quantity: "volume", description: "Volume", unit: "m³", exp: 2}},
	{first: 0x14, last: 0x17, vib: vib{quantity: "reactive_power", description: "Reactive power", unit: "kvar", exp: -3}},
	{first: 0x18, last: 0x19, vib: vib{quantity: "mass", description: "Mass", unit: "kg", exp: 5}},
	{first: 0x1A, last: 0x1B, vib: vib{quantity: "humidity", description: "Relative humidity", unit: "%", exp: -1}},
	{first: 0x20, last: 0x20, vib: vib{quantity: "volume", description: "Volume", unit: "ft³"}},
	{first: 0x21, last: 0x21, vib: vib{quantity: "volume", description: "Volume", unit: "ft³", exp: -1}},
	{first: 0x22, last: 0x23, vib: vib{quantity: "volume", description: "Volume", unit: "gal", exp: -1}},
	{first: 0x24, last: 0x24, vib: vib{quantity: "volume_flow", description: "Volume flow", unit: "gal/min", exp: -3}},
	{first: 0x25, last: 0x25, vib: vib{quantity: "volume_flow", description: "Volume flow", unit: "gal/min"}},
	{first: 0x26, last: 0x26, vib: vib{quantity: "volume_flow", description: "Volume flow", unit: "gal/h"}},
	{first: 0x28, last: 0x29, vib: vib{quantity: "power", description: "Power", unit: "W", exp: 5}},
	{first: 0x2A, last: 0x2A, vib: vib{quantity: "phase_voltage", description: "Phase between voltages", unit: "°", exp: -1}},
	{first: 0x2B, last: 0x2B, vib: vib{quantity: "phase_current", description: "Phase between voltage and current", unit: "°", exp: -1}},
	{first: 0x2C, last: 0x2F, vib: vib{quantity: "frequency", description: "Frequency", unit: "Hz", exp: -3}},
	{first: 0x30, last: 0x31, vib: vib{quantity: "power", description: "Power", unit: "kJ/h", exp: 5}},
	{first: 0x34, last: 0x37, vib: vib{quantity: "apparent_power", description: "Apparent power", unit: "kVA", exp: -3}},
	{first: 0x58, last: 0x5B, vib: vib{quantity: "flow_temperature", description: "Flow temperature", unit: "°F", exp: -3}},
	{first: 0x5C, last: 0x5F, vib: vib{quantity: "return_temperature", description: "Return temperature", unit: "°F", exp: -3}},
	{first: 0x60, last: 0x63, vib: vib{quantity: "temperature_difference", description: "Temperature difference", unit: "°F", exp: -3}},
	{first: 0x64, last: 0x67, vib: vib{quantity: "external_temperature", description: "External temperature", unit: "°F", exp: -3}},
	{first: 0x70, last: 0x73, vib: vib{quantity: "temperature_limit", description: "Temperature limit", unit: "°F", exp: -3}},
	{first: 0x74, last: 0x77, vib: vib{quantity: "temperature_limit", description: "Temperature limit", unit: "°C", exp: -3}},
	{first: 0x78, last: 0x7F, vib: vib{quantity: "maximum_power", description: "Cumulative maximum power", unit: "W", exp: -3}},
}

// refusals are the VIFEs with which a meter says why a record has no value
// (table 16).
var refusals = map[byte]string{
	0x01: "too many DIFE", 0x02: "storage number not implemented", 0x03: "unit number not implemented",
	0x04: "tariff number not implemented", 0x05: "function not implemented", 0x06: "data class not implemented",
	0x07: "data size not implemented", 0x0B: "too many VIFE", 0x0C: "illegal VIF group", 0x0D: "illegal VIF exponent",
	0x0E: "VIF and DIF do not match", 0x0F: "action not implemented", 0x15: "no data available",
	0x16: "data overflow", 0x17: "data underflow", 0x18: "data error", 0x1C: "premature end of record",
}

// per are the VIFEs from 0x20 on that divide or multiply the unit.
var per = [...]string{"/s", "/min", "/h", "/d", "/week", "/month", "/year", "/rev", "/pulse in 0", "/pulse in 1",
	"/pulse out 0", "/pulse out 1", "/l", "/m³", "/kg", "/K", "/kWh", "/GJ", "/kW", "/(K·l)", "/V", "/A",
	"·s", "·s/V", "·s/A"}

// notes are the VIFEs that say which value of a quantity a record is.
var notes = map[byte]string{
	0x12: "average", 0x14: "relative deviation", 0x3A: "uncorrected", 0x3B: "forward", 0x3C: "reverse",
	0x3E: "at base conditions", 0x40: "lower limit", 0x48: "upper limit",
	0x68: "during lower limit exceed", 0x69: "leakage", 0x6C: "during upper limit exceed", 0x6D: "overflow",
	0x7E: "future",
}

// phases are the VIFEs behind 0xFC (table 17).
var phases = map[byte]string{
	0x01: "L1", 0x02: "L2", 0x03: "L3", 0x04: "N", 0x05: "L1-L2", 0x06: "L2-L3", 0x07: "L3-L1",
	0x08: "Q1", 0x09: "Q2", 0x0A: "Q3", 0x0B: "Q4", 0x0C: "import less export", 0x10: "import plus export",
	0x13: "to the meter", 0x14: "from the meter",
}

// extend applies a VIFE of the combinable table (table 15).
//
//nolint:gocyclo // one case per run of codes
func (v *vib) extend(e byte) {
	switch {
	case refusals[e] != "":
		v.missing = refusals[e]
	case e >= 0x20 && int(e) < 0x20+len(per):
		v.unit += per[e-0x20]
	case e == 0x39:
		v.date("start")
	case notes[e] != "":
		v.note(notes[e])
	case e == 0x41, e == 0x49: // how many times a limit was exceeded
		v.unit, v.exp, v.mul, v.div = "", 0, 0, 0
		v.note(limit(e) + " exceeds")
	case e >= 0x42 && e <= 0x4F && e&2 != 0: // 0100 u f1b
		v.date(edge(e>>2&1, e&1) + " of " + limit(e) + " exceed")
	case e >= 0x50 && e <= 0x5F: // 0101 u f nn
		v.lasting(seconds + int(e&3))
		v.note("duration of " + first(e>>2&1) + " " + limit(e) + " exceed")
	case e >= 0x60 && e <= 0x67: // 0110 0 f nn
		v.lasting(seconds + int(e&3))
		v.note("duration of " + first(e>>2&1))
	case e >= 0x6A && e <= 0x6F && e&2 != 0: // 0110 1 f1b
		v.date(edge(e>>2&1, e&1))
	case e >= 0x70 && e <= 0x77:
		v.exp += int(e&7) - 6
	case e >= 0x78 && e <= 0x7B: // a constant to add: said, not added, the unit it is in depends on the meter
		v.note(fmt.Sprintf("offset 10^%d", int(e&3)-3))
	case e == 0x7D:
		v.exp += 3
	default:
		v.note(fmt.Sprintf("VIFE %02X", e))
	}
}

func (v *vib) note(s string) { v.description += ", " + s }

// date makes a record of the moment of something the date itself.
func (v *vib) date(of string) {
	v.note("date of " + of)
	v.unit, v.moment = "", true
}

func limit(e byte) string {
	if e>>3&1 == 1 {
		return "upper limit"
	}
	return "lower limit"
}

func first(b byte) string {
	if b == 1 {
		return "last"
	}
	return "first"
}

func edge(last, end byte) string {
	if end == 1 {
		return "end of " + first(last)
	}
	return "begin of " + first(last)
}
