//go:build race

package app

// raceEnabled reports whether the race detector instruments this test binary.
// Instrumentation slows every draw about tenfold, so sweeps that only add
// render volume trim their largest sizes under it.
const raceEnabled = true
