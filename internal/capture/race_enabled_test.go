//go:build race

package capture

// raceEnabled reports whether the race detector instruments this test binary.
// The SQLite driver is pure Go, so instrumentation slows every commit several
// times over and a wall-clock burst stops measuring production cost.
const raceEnabled = true
