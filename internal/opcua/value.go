package opcua

import (
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/gopcua/opcua/ua"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Value is what the server says of a point.
type Value struct {
	// Value is a Go number, a bool or a string.
	Value interface{}
	// Quality and Reason translate the server's status code, Err has it when
	// there is no value to use.
	Quality int
	Reason  string
	Err     error
	// Refused: the server has nothing to say of the point, until somebody
	// changes the address, or the server.
	Refused bool
	// SourceUs is the time the source gave to the value, in microseconds.
	SourceUs int64
}

// statusError is a status code with its name as the specification writes it,
// which is what the documentation of a server uses.
type statusError ua.StatusCode

func (e statusError) Error() string {
	d, ok := ua.StatusCodes[ua.StatusCode(e)]
	if !ok {
		return fmt.Sprintf("status 0x%08X", uint32(e))
	}
	name := strings.ReplaceAll(strings.TrimPrefix(d.Name, "Status"), "ID", "Id")
	if d.Text == "" {
		return name
	}
	return name + ": " + strings.TrimSuffix(d.Text, ".")
}

func (e statusError) Unwrap() error { return ua.StatusCode(e) }

// codeOf is a status without what does not change its meaning: the lower half
// says where a value stands in a history, and that a structure changed.
func codeOf(s ua.StatusCode) ua.StatusCode { return s &^ 0xFFFF }

func isBad(s ua.StatusCode) bool { return s>>31 == 1 }

// sessionLost says if a code means that the session is over, for every
// request.
func sessionLost(s ua.StatusCode) bool {
	switch codeOf(s) {
	case ua.StatusBadSecureChannelIDInvalid, ua.StatusBadSecureChannelClosed, ua.StatusBadSecureChannelTokenUnknown,
		ua.StatusBadSessionIDInvalid, ua.StatusBadSessionClosed, ua.StatusBadSessionNotActivated,
		ua.StatusBadConnectionClosed, ua.StatusBadServerNotConnected, ua.StatusBadCommunicationError, ua.StatusBadTimeout,
		ua.StatusBadShutdown, ua.StatusBadServerHalted, ua.StatusBadTCPSecureChannelUnknown, ua.StatusBadTCPInternalError,
		ua.StatusBadSecurityChecksFailed, ua.StatusBadSequenceNumberInvalid:
		return true
	}
	return false
}

// meaning translates a status code of a value into the platform's quality.
func meaning(s ua.StatusCode) (quality int, reason string, refused bool) {
	code := codeOf(s)
	switch {
	case isBad(code):
		quality = models.QualityBad
	case code>>30 == 1:
		quality = models.QualityUncertain
	default:
		return models.QualityGood, "", false
	}
	switch code {
	case ua.StatusBadNodeIDUnknown, ua.StatusBadNodeIDInvalid, ua.StatusBadAttributeIDInvalid, ua.StatusBadIndexRangeInvalid,
		ua.StatusBadIndexRangeNoData, ua.StatusBadDataEncodingInvalid, ua.StatusBadDataEncodingUnsupported, ua.StatusBadResponseTooLarge:
		return quality, models.ReasonConfig, true
	case ua.StatusBadNotReadable, ua.StatusBadUserAccessDenied:
		return quality, models.ReasonDevice, true
	case ua.StatusBadConfigurationError, ua.StatusUncertainConfigurationError:
		return quality, models.ReasonConfig, false
	case ua.StatusBadSensorFailure, ua.StatusUncertainSensorNotAccurate, ua.StatusUncertainSensorCalibration:
		return quality, models.ReasonSensor, false
	case ua.StatusBadNoCommunication, ua.StatusBadCommunicationError, ua.StatusBadNotConnected, ua.StatusBadConnectionClosed, ua.StatusBadTimeout,
		ua.StatusUncertainNoCommunicationLastUsableValue, ua.StatusUncertainLastUsableValue:
		return quality, models.ReasonComm, false
	case ua.StatusBadWaitingForInitialData, ua.StatusBadNoData, ua.StatusBadNoDataAvailable, ua.StatusUncertainInitialValue:
		return quality, models.ReasonNoData, false
	case ua.StatusBadOutOfRange, ua.StatusUncertainEngineeringUnitsExceeded:
		return quality, models.ReasonRange, false
	case ua.StatusUncertainSimulatedValue:
		return quality, models.ReasonSimulated, false
	}
	return quality, models.ReasonDevice, false
}

// value reads what the server answered for a point.
func (p Point) value(dv *ua.DataValue) Value {
	if p.wrong != nil {
		return Value{Quality: models.QualityBad, Reason: models.ReasonConfig, Err: p.wrong, Refused: true}
	}
	if dv == nil {
		return Value{}
	}
	var v Value
	if t := dv.SourceTimestamp; t.Unix() > 0 {
		v.SourceUs = t.UnixMicro()
	}
	v.Quality, v.Reason, v.Refused = meaning(dv.Status)
	if v.Quality == models.QualityBad {
		v.Err = statusError(codeOf(dv.Status))
		return v
	}
	if dv.Value == nil || dv.Value.Type() == ua.TypeIDNull {
		return v
	}
	var err error
	if v.Value, err = p.pick(dv.Value); err != nil {
		v.Quality, v.Reason, v.Err, v.Refused = models.QualityBad, models.ReasonConfig, err, true
	}
	return v
}

// pick takes the point's scalar out of the node's value.
func (p Point) pick(v *ua.Variant) (interface{}, error) {
	content := v.Value()
	if raw, ok := content.([]byte); ok && p.element && !v.Has(ua.VariantArrayValues) {
		// Some servers show an array of bytes as a ByteString.
		content = ua.ByteArray(raw)
	} else if !v.Has(ua.VariantArrayValues) {
		if p.element {
			return nil, fmt.Errorf("the node is not an array: write its address without [%d]", p.index)
		}
		return scalar(content)
	}
	list := reflect.ValueOf(content)
	if !p.element {
		return nil, fmt.Errorf("the node is an array of %d elements: write the one to read after its address, as %s[0]", list.Len(), p)
	}
	i := p.index
	if list.Len() == 1 {
		i = 0 // the server sent only the element, as it was asked to
	}
	if i >= list.Len() {
		return nil, fmt.Errorf("the array has only %d elements", list.Len())
	}
	return scalar(list.Index(i).Interface())
}

// scalar turns a value of OPC UA into a Go number, a bool or a text.
func scalar(v interface{}) (interface{}, error) {
	switch x := v.(type) {
	case bool, int8, uint8, int16, uint16, int32, uint32, int64, uint64, float32, float64, string:
		return x, nil
	case time.Time:
		if x.IsZero() {
			return "", nil
		}
		return x.UTC().Format(time.RFC3339Nano), nil
	case []byte:
		return hex.EncodeToString(x), nil
	case ua.XMLElement:
		return string(x), nil
	case ua.StatusCode:
		return uint32(x), nil
	case *ua.GUID:
		return x.String(), nil
	case *ua.NodeID:
		return x.String(), nil
	case *ua.ExpandedNodeID:
		return x.String(), nil
	case *ua.QualifiedName:
		return x.Name, nil
	case *ua.LocalizedText:
		return x.Text, nil
	case *ua.Variant:
		if !x.Has(ua.VariantArrayValues) {
			return scalar(x.Value())
		}
	}
	if k := reflect.ValueOf(v).Kind(); k == reflect.Slice {
		return nil, errors.New("the node is an array of more than one dimension, which cannot be read")
	}
	return nil, errors.New("the node is a structure: read the nodes of its members, if the server has them")
}
