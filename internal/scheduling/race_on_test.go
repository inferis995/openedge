//go:build race

package scheduling

// The race detector slows the scheduler about tenfold.
const raceEnabled = true
