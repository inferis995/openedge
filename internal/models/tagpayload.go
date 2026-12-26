package models

// TagPayload is the JSON body of every value on the Unified Namespace,
// uns/{org}/{site}/{area}/{line}/{machine}/{measure} (internal/topics): the
// contract between the drivers that publish and the services that consume
// (core-api, engine-historian and the cloud bridge). The value is in
// engineering units already: the driver converts it, nobody after it does.
type TagPayload struct {
	TagID     int         `json:"tag_id"`
	OrgID     int         `json:"org_id"`
	Value     interface{} `json:"v"`
	Timestamp int64       `json:"ts"`
	Quality   int         `json:"q"` // QualityGood, QualityUncertain, QualityBad

	// Reason says why the value is not good (a Reason… code of quality.go:
	// comm_failure, sensor_failure, out_of_range…), or why a good one is not
	// the device's own (manual). Omitted when there is nothing to say.
	Reason string `json:"qr,omitempty"`

	// SourceUs is the moment the device itself stamped the value, in
	// microseconds since the Unix epoch: an IEC 60870-5-104 CP56Time2a, a
	// DNP3 event time, an OPC UA SourceTimestamp. Present only when the
	// device sent one; Timestamp is in milliseconds.
	// The sequence of events (internal/soe, docs/modules/SOE.md) orders by
	// it and flags every value without it as timed on arrival.
	SourceUs int64 `json:"sts,omitempty"`

	// Past marks a change the device recorded by itself and sent late, older
	// than the value that is current: it belongs in the history at its own
	// time and changes nothing on a screen. It is not retained: a client that
	// connects later reads the current value.
	Past bool `json:"past,omitempty"`

	// Lost says the platform gave a current value its bad quality, because its
	// gateway is gone: only in the current values, never sent by a driver. A
	// device its driver cannot reach has the same reason, and is not back when
	// the gateway is.
	Lost bool `json:"lost,omitempty"`
}
