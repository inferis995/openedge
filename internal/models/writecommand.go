package models

import "time"

// WriteCommand is the body of every cmd/write/{gateway} message: the platform
// asking a driver to write one value to one tag.
//
// It was declared five times — once in each of four drivers and once more in
// each publisher — and a field added to one copy reaches no other. IssuedAt is
// such a field: a publisher that does not set it produces commands that never
// expire, and a driver that does not read it executes them however old they
// are. See internal/commands for why that matters.
type WriteCommand struct {
	// ID ties the command to its result (WriteResult.ID).
	ID       string      `json:"id,omitempty"`
	TagID    int         `json:"tag_id"`
	Code     string      `json:"code"`
	Value    interface{} `json:"value"`
	DataType string      `json:"data_type"`

	// IssuedAt is when the command was given, in Unix milliseconds. Zero only
	// from a publisher older than the field.
	IssuedAt int64 `json:"issued_at,omitempty"`

	// RecipeRunID ties the write to a recipe load, so its result can be
	// recorded against the run.
	RecipeRunID int64 `json:"recipe_run_id,omitempty"`

	// Release, on a BACnet point, relinquishes the command this platform
	// holds at its priority instead of writing Value: the point falls back
	// to a lower priority, or to its relinquish default.
	Release bool `json:"release,omitempty"`
}

// NewWriteCommand builds a command stamped with the current time. Publishers
// use it rather than a literal so the stamp cannot be forgotten.
func NewWriteCommand(tagID int, code string, value interface{}, dataType string) WriteCommand {
	return WriteCommand{
		TagID:    tagID,
		Code:     code,
		Value:    value,
		DataType: dataType,
		IssuedAt: time.Now().UnixMilli(),
	}
}

// WriteResult is the body of cmd/write/result/{gateway}: what the device made
// of a command.
type WriteResult struct {
	ID      string `json:"id,omitempty"`
	TagID   int    `json:"tag_id"`
	Success bool   `json:"success"`
	Message string `json:"message"`
	// ReadBack is what the device holds after the write, in its own units,
	// when it could be read.
	ReadBack    interface{} `json:"read_back,omitempty"`
	Timestamp   int64       `json:"ts"`
	RecipeRunID int64       `json:"recipe_run_id,omitempty"`
}
