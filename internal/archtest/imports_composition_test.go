package archtest

import "testing"

// transportAdapters reach Twitch or the SQLite file. Only the composition
// root builds them; every other package gets them through a port (ADR 0011,
// T-132).
var transportAdapters = []string{
	"internal/twitch/irc", "internal/twitch/helix", "internal/twitch/eventsub", "internal/history/sqlite",
}

func TestOnlyBootstrapImportsTransportAdapters(t *testing.T) {
	t.Parallel()
	graphs := loadGraphs(t)
	for _, pkg := range sortedKeys(graphs.production) {
		if pkg == "internal/bootstrap" {
			continue
		}
		for _, imp := range graphs.production[pkg] {
			if matchesAny(transportAdapters, imp) {
				t.Errorf("%s -> %s: only internal/bootstrap builds transport adapters; take a port from it (ADR 0011)", pkg, imp)
			}
		}
	}
}
