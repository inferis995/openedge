package models

// The quality of a value, as every payload carries it in "q": how far the
// value can be trusted. One scale for the whole platform; the protocols'
// own qualities (OPC UA status codes, IEC 104 quality bits, DNP3 flags,
// Sparkplug's 192/64/0) are mapped onto it where they are read.
const (
	// QualityGood: the device gave this value and nothing says otherwise.
	QualityGood = 0
	// QualityUncertain: a value exists but something about it is not as it
	// should be (held at the end of its range, simulated, marked doubtful by
	// the device). It is shown and stored, and marked.
	QualityUncertain = 1
	// QualityBad: there is no usable value. The payload carries the last one
	// known, so a screen can show it grayed; nothing may compute with it.
	QualityBad = 2
)

// Why a value is not good (or, for a value forced by hand, why a good value
// is not the device's): the payload's "qr". A quality alone leaves the
// person in front of the screen guessing between a broken sensor, a cut
// cable and a wrong address, which are three different phone calls.
//
// The codes are part of the wire format: rename none, add at the end.
const (
	// ReasonComm: the device did not answer, or the link to it is down.
	ReasonComm = "comm_failure"
	// ReasonDevice: the device answered, and refused this point or said its
	// own value is not valid.
	ReasonDevice = "device_error"
	// ReasonSensor: the reading is outside what a working sensor can give
	// (a broken wire, a short circuit, NaN).
	ReasonSensor = "sensor_failure"
	// ReasonRange: the reading is beyond the configured range and the value
	// is held at its end.
	ReasonRange = "out_of_range"
	// ReasonConfig: the address or the data type of the tag does not fit the
	// device. Nothing will change until the tag is corrected.
	ReasonConfig = "config_error"
	// ReasonStale: the source has been silent for longer than the tag allows.
	ReasonStale = "stale"
	// ReasonNoData: nothing has been received since the driver started.
	ReasonNoData = "no_data"
	// ReasonDisabled: the tag or its gateway is switched off on purpose.
	ReasonDisabled = "disabled"
	// ReasonManual: a person forced the value.
	ReasonManual = "manual"
	// ReasonSimulated: the value is generated, there is no device behind it.
	ReasonSimulated = "simulated"
	// ReasonInput: a calculated value whose inputs are not good.
	ReasonInput = "input_not_good"
)

// Reasons is every code, in the order they are declared.
var Reasons = []string{ReasonComm, ReasonDevice, ReasonSensor, ReasonRange, ReasonConfig, ReasonStale,
	ReasonNoData, ReasonDisabled, ReasonManual, ReasonSimulated, ReasonInput}

// WorstQuality is the lower of two qualities: what a value made of both has.
func WorstQuality(a, b int) int {
	if a > b {
		return a
	}
	return b
}
