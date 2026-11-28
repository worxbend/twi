//go:build race

package history

// raceEnabled reports whether the race detector instruments this test binary.
// The SQLite driver is pure Go, so instrumentation slows every statement
// several times over and wall-clock budgets stop measuring production cost.
const raceEnabled = true
