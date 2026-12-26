package scaling

// Apply is the value of Convert alone. A reading that is not a measurement is
// returned as it came.
func Apply(raw interface{}, cfg Config) interface{} { //nolint:gocritic // hugeParam: a value
	if res := Convert(raw, &cfg); res.Value != nil {
		return res.Value
	}
	return raw
}
