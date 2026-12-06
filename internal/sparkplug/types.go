package sparkplug

import (
	"time"
)

// SparkplugB Protocol Constants
const (
	// Topic namespace for Sparkplug B
	Namespace = "spBv1.0"

	// Message types
	MessageTypeDBIRTH = "DBIRTH" // Device birth (initial data on connect)
	MessageTypeNBIRTH = "NBIRTH" // Node birth (edge node startup)
	MessageTypeDDATA  = "DDATA"  // Device data (regular updates)
	MessageTypeNDATA  = "NDATA"  // Node data
	MessageTypeDDEATH = "DDEATH" // Device death (disconnect)
	MessageTypeNDEATH = "NDEATH" // Node death
	MessageTypeDCMD   = "DCMD"   // Device command
	MessageTypeNCMD   = "NCMD"   // Node command
)

// Quality constants (Sparkplug B uses different values than legacy)
const (
	QualityGood   = 192 // Good quality
	QualityBad    = 0   // Bad quality
	QualityUncert = 64  // Uncertain quality
)

// MetricDataType represents the Sparkplug B data type enum
type MetricDataType int32

const (
	DataTypeUnknown         MetricDataType = 0
	DataTypeInt8            MetricDataType = 1
	DataTypeInt16           MetricDataType = 2
	DataTypeInt32           MetricDataType = 3
	DataTypeInt64           MetricDataType = 4
	DataTypeUInt8           MetricDataType = 5
	DataTypeUInt16          MetricDataType = 6
	DataTypeUInt32          MetricDataType = 7
	DataTypeUInt64          MetricDataType = 8
	DataTypeFloat           MetricDataType = 9
	DataTypeDouble          MetricDataType = 10
	DataTypeBoolean         MetricDataType = 11
	DataTypeString          MetricDataType = 12
	DataTypeDateTime        MetricDataType = 13
	DataTypeText            MetricDataType = 14
	DataTypeUUID            MetricDataType = 15
	DataTypeDataSet         MetricDataType = 16
	DataTypeBytes           MetricDataType = 17
	DataTypeFile            MetricDataType = 18
	DataTypeTemplate        MetricDataType = 19
	DataTypePropertySet     MetricDataType = 20
	DataTypePropertySetList MetricDataType = 21
	// Array types
	DataTypeInt8Array     MetricDataType = 22
	DataTypeInt16Array    MetricDataType = 23
	DataTypeInt32Array    MetricDataType = 24
	DataTypeInt64Array    MetricDataType = 25
	DataTypeUInt8Array    MetricDataType = 26
	DataTypeUInt16Array   MetricDataType = 27
	DataTypeUInt32Array   MetricDataType = 28
	DataTypeUInt64Array   MetricDataType = 29
	DataTypeFloatArray    MetricDataType = 30
	DataTypeDoubleArray   MetricDataType = 31
	DataTypeBooleanArray  MetricDataType = 32
	DataTypeStringArray   MetricDataType = 33
	DataTypeDateTimeArray MetricDataType = 34
)

// Config holds Sparkplug B client configuration
type Config struct {
	// MQTT connection settings
	MQTTHost     string
	MQTTPort     int
	MQTTClientID string
	MQTTUsername string
	MQTTPassword string

	// Sparkplug B identity
	GroupID    string // Organization-Site combination (e.g., "acme-corp-factory1")
	EdgeNodeID string // Area-Gateway combination (e.g., "production-plc01")

	// Options
	EnableLegacy bool // Also publish to legacy topics (default: true)
}

// TagData represents a tag value to be published
type TagData struct {
	TagID int
	// DeviceID is the tag ALIAS and becomes the Sparkplug METRIC NAME.
	// It is NOT the device_id of the topic: a tag is a metric of a device, and
	// the device is the gateway announced by DBIRTH. Publishing each tag as its
	// own device_id (the old behaviour) named devices no DBIRTH ever declared,
	// so compliant hosts dropped every value. The name is kept to avoid a
	// sweeping rename across five drivers.
	DeviceID  string
	Value     interface{} // The actual value
	DataType  string      // Ralph data type: BOOL, INT, UINT, DINT, REAL, STRING
	Timestamp int64       // Unix timestamp in milliseconds
	Quality   int         // 0 = Good, 1 = Uncertain, 2 = Bad (legacy format)
	OrgID     int         // Organization ID
	// EUScaled says the publisher already converted Value to engineering
	// units, so no consumer should convert it again. See models.TagPayload.
	EUScaled bool
}

// Metric represents a single Sparkplug B metric
type Metric struct {
	Name string `json:"name"`
	// Alias is the metric's number (OpenEdge: the tag id), declared with the
	// name in a birth and used alone in the data messages after it. 0: none.
	Alias        uint64         `json:"alias,omitempty"`
	DataType     MetricDataType `json:"data_type"`
	Timestamp    int64          `json:"timestamp"`
	Quality      int32          `json:"quality"`
	Value        interface{}    `json:"value"`
	IsHistorical bool           `json:"is_historical"`
	IsNull       bool           `json:"is_null"`
	// Properties follow the quality in the metric's PropertySet (engUnit,
	// engLow, engHigh, …).
	Properties []Property `json:"properties,omitempty"`
}

// Property is one entry of a metric's PropertySet. Value is a string, a
// bool, an int64 or a float32/float64, as Type says.
type Property struct {
	Key   string         `json:"key"`
	Type  MetricDataType `json:"type"`
	Value interface{}    `json:"value"`
}

// Payload represents a complete Sparkplug B payload
type Payload struct {
	Timestamp int64    `json:"timestamp"`
	Seq       uint64   `json:"seq"`
	UUID      string   `json:"uuid"`
	Metrics   []Metric `json:"metrics"`
	// NoSeq leaves the sequence number out: an NDEATH has none.
	NoSeq bool `json:"-"`
}

// TopicInfo contains parsed Sparkplug B topic information
type TopicInfo struct {
	Namespace   string // spBv1.0
	GroupID     string // Organization-Site
	MessageType string // DDATA, DBIRTH, etc.
	EdgeNodeID  string // Area-Gateway
	DeviceID    string // Tag alias
}

// DataTypeMapping maps Ralph data types to Sparkplug B data types
var DataTypeMapping = map[string]MetricDataType{
	"BOOL":    DataTypeBoolean,
	"INT":     DataTypeInt16,
	"UINT":    DataTypeUInt16,
	"DINT":    DataTypeInt32,
	"REAL":    DataTypeFloat,
	"STRING":  DataTypeString,
	"FLOAT32": DataTypeFloat,
	"FLOAT64": DataTypeDouble,
}

// ConvertLegacyQualityToSparkplug converts legacy quality (0,1,2) to Sparkplug quality
func ConvertLegacyQualityToSparkplug(legacyQuality int) int32 {
	switch legacyQuality {
	case 0:
		return QualityGood
	case 1:
		return QualityUncert
	case 2:
		return QualityBad
	default:
		return QualityGood
	}
}

// ConvertSparkplugToLegacyQuality converts Sparkplug quality to legacy quality (0,1,2)
func ConvertSparkplugToLegacyQuality(sparkplugQuality int32) int {
	switch {
	case sparkplugQuality >= 192:
		return 0 // Good
	case sparkplugQuality >= 64:
		return 1 // Uncertain
	default:
		return 2 // Bad
	}
}

// GetTimestamp returns current timestamp in milliseconds
func GetTimestamp() int64 {
	return time.Now().UnixMilli()
}
