package archtest

// knownViolations lists production edges that break productionRules.
// Empty since T-110: a new edge fails instead of being grandfathered.
// Never add one to land a new edge: amend ADR 0011 and productionRules instead.
var knownViolations = map[string]string{}

// knownTestViolations lists test-file edges that break testFileRules.
// Empty since T-178: a new edge fails instead of being grandfathered.
var knownTestViolations = map[string]string{}

// knownFlockSites lists files outside internal/privatefs that still take
// file locks themselves (ARCH-022).
var knownFlockSites = map[string]string{}
