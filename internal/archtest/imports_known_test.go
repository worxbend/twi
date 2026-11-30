package archtest

// knownViolations lists production edges that break productionRules at
// b7702a9, each with the plan task that removes it (plan 3.4, ADR 0011).
// Remove an entry in the commit that removes its edge. Never add one to land
// a new edge: amend ADR 0011 and productionRules instead.
var knownViolations = map[string]string{
	"internal/producer -> internal/sendquota": "T-110",
}

// knownTestViolations lists test-file edges that break testFileRules.
// Empty since T-178: a new edge fails instead of being grandfathered.
var knownTestViolations = map[string]string{}

// knownFlockSites lists files outside internal/privatefs that still take
// file locks themselves (ARCH-022).
var knownFlockSites = map[string]string{}
