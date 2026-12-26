package models

import (
	"errors"
	"fmt"
)

// FieldError is a setting that cannot be as given: which one, a code the web
// interface has a sentence for, and the limits it broke. The message is for
// whoever reads the answer as it is.
type FieldError struct {
	Field string // its JSON name
	Code  string
	// Min and Max are the limits of FieldOutOfRange, Max alone the most
	// characters of FieldTooLong.
	Min, Max *float64
	Message  string
}

// What can be wrong with a setting.
const (
	FieldRequired         = "required"
	FieldTooLong          = "too_long"
	FieldOutOfRange       = "out_of_range"
	FieldNegative         = "negative"
	FieldBadChoice        = "bad_choice"
	FieldControlCharacter = "control_character"
	FieldTaken            = "taken"
	FieldNotAbove         = "not_above"   // the upper of two limits is not above the lower
	FieldEmptyRange       = "empty_range" // a range that begins where it ends
	// FieldInvalid: only the message says what is wrong.
	FieldInvalid = "invalid"
)

func (e *FieldError) Error() string { return e.Message }

// AsFieldError is the FieldError in err, or nil.
func AsFieldError(err error) *FieldError {
	var e *FieldError
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// BadField refuses a setting.
func BadField(field, code, format string, args ...interface{}) error {
	return &FieldError{Field: field, Code: code, Message: fmt.Sprintf(format, args...)}
}

func tooLong(field string, most int, what string) error {
	m := float64(most)
	return &FieldError{Field: field, Code: FieldTooLong, Max: &m, Message: fmt.Sprintf("%s is longer than %d characters", what, most)}
}

// OutOfRange refuses a number outside its limits.
func OutOfRange(field string, least, most float64, format string, args ...interface{}) error {
	return &FieldError{Field: field, Code: FieldOutOfRange, Min: &least, Max: &most, Message: fmt.Sprintf(format, args...)}
}
