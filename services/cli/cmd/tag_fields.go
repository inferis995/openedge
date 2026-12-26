package cmd

import (
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// tagFields is every setting of a tag a person changes. gateway_id is asked at
// creation; forcing has its own command (tags force).
var tagFields = []field{
	{name: "alias", kind: "string", help: "Name of the tag, for programs and screens"},
	{name: "code", kind: "string", help: "Address on the device, in the gateway's protocol: DB10.DBD4, 40001, ns=2;s=Temp"},
	{name: "description", kind: "string", help: "What the point is, for people"},
	{name: "data_type", kind: "string", enum: models.DataTypeNames(), help: "What the device holds"},
	{name: "byte_order", kind: "string", enum: append([]string{""}, models.ByteOrders...), help: "Byte order of a value wider than a register; empty: the gateway's"},
	{name: "json_path", kind: "string", null: true, help: "Where the value is in a JSON payload, as data.temp; none: the whole payload"},
	{name: "sort_order", kind: "number", help: "Position in the lists"},

	{name: "enabled", kind: "boolean", help: "The tag is read; false keeps it with its history"},
	{name: "scan_rate_ms", kind: "integer", null: true, limit: []float64{models.MinScanRateMs, models.MaxScanRateMs}, help: "How often it is read, in ms; none: as its gateway"},
	{name: "stale_after_s", kind: "integer", null: true, limit: []float64{1, 31622400}, help: "Seconds of silence after which the value is not good; none: as its gateway"},
	{name: "publish_deadband", kind: "number", limit: []float64{0}, help: "Smallest change published, in engineering units; 0: every change"},

	{name: "historize", kind: "boolean", help: "Store the values in the history"},
	{name: "historize_mode", kind: "string", enum: []string{models.HistorizeOnChange, models.HistorizeAll, models.HistorizeInterval}, help: "Which readings are stored"},
	{name: "historize_deadband", kind: "number", limit: []float64{0}, help: "Smallest change stored, in engineering units"},
	{name: "historize_min_interval_ms", kind: "integer", limit: []float64{0, 86400000}, help: "Shortest time between two stored readings, in ms; the interval itself in mode interval"},
	{name: "historize_max_interval_s", kind: "integer", null: true, limit: []float64{0, 31536000}, help: "Store a reading at least this often, in seconds; none: the installation's setting"},
	{name: "trend_line", kind: "string", enum: []string{models.TrendLineAuto, models.TrendLineLinear, models.TrendLineStep}, help: "How the trend joins two readings"},

	{name: "scaling_enabled", kind: "boolean", help: "Convert the device's value to engineering units"},
	{name: "scaling_mode", kind: "string", enum: scalingModes(), help: "Shape of the conversion"},
	{name: "scaling_raw_min", kind: "number", help: "Device value at the start of the range"},
	{name: "scaling_raw_max", kind: "number", help: "Device value at the end of the range"},
	{name: "scaling_eu_min", kind: "number", help: "Engineering value at the start of the range"},
	{name: "scaling_eu_max", kind: "number", help: "Engineering value at the end of the range"},
	{name: "scaling_clamp", kind: "boolean", help: "Hold a value beyond the range at its end"},
	{name: "scaling_cutoff", kind: "number", limit: []float64{0}, help: "Below this percent of the range the value is its start"},
	{name: "scaling_table", kind: "table", null: true, help: "Points of mode table"},
	{name: "raw_fault_low", kind: "number", null: true, help: "Below this device value the sensor is broken: bad quality"},
	{name: "raw_fault_high", kind: "number", null: true, help: "Above this device value the sensor is broken: bad quality"},
	{name: "filter_s", kind: "number", limit: []float64{0, 3600}, help: "Time constant that smooths a noisy reading, in seconds; 0: none"},
	{name: "invert", kind: "boolean", help: "Turn a BOOL over"},
	{name: "eu_unit", kind: "string", help: "Engineering unit, as bar"},
	{name: "eu_decimals", kind: "integer", limit: []float64{0, 10}, help: "Decimals shown"},
	{name: "value_labels", kind: "labels", null: true, help: "Text shown for a value"},

	{name: "write_access", kind: "string", enum: []string{models.WriteAccessNone, models.WriteAccessOperate, models.WriteAccessAdmin}, help: "Who may write it: nobody, whoever may write tags, administrators"},
	{name: "write_min", kind: "number", null: true, help: "Lowest value that can be written, in engineering units"},
	{name: "write_max", kind: "number", null: true, help: "Highest value that can be written, in engineering units"},
}

// alarmFields are the settings of a tag's alarm most have; the API has more
// (docs/modules/ALARMS.md).
var alarmFields = []field{
	{name: "id", kind: "integer", help: "Of an alarm to keep"},
	{name: "alarm_type", kind: "string", enum: []string{"high", "high_high", "low", "low_low", "bool_true", "bool_false", "comm_loss", "frozen"},
		help: "comm_loss: no good reading for delay_seconds; frozen: no change for delay_seconds"},
	{name: "threshold", kind: "number", help: "In engineering units, for high and low"},
	{name: "deadband", kind: "number", limit: []float64{0}, help: "How far back it must go before the alarm ends"},
	{name: "delay_seconds", kind: "integer", limit: []float64{0}, help: "How long it must last before the alarm starts"},
	{name: "severity", kind: "string", enum: []string{"info", "warning", "critical"}, help: "How serious it is"},
	{name: "message", kind: "string", help: "What a person reads"},
	{name: "enabled", kind: "boolean", help: "false keeps the alarm switched off (default true)"},
	{name: "priority", kind: "integer", limit: []float64{1, 4}, help: "1 critical to 4 low (default: from the severity)"},
}

func scalingModes() []string {
	out := make([]string, len(scaling.Modes))
	for i, m := range scaling.Modes {
		out[i] = string(m)
	}
	return out
}
