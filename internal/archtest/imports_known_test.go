package archtest

// knownViolations lists production edges that break productionRules at
// b7702a9, each with the plan task that removes it (plan 3.4, ADR 0011).
// Remove an entry in the commit that removes its edge. Never add one to land
// a new edge: amend ADR 0011 and productionRules instead.
var knownViolations = map[string]string{
	"internal/cli -> internal/assets":               "T-132",
	"internal/cli -> internal/sendquota":            "T-132",
	"internal/cli -> internal/storage":              "T-132",
	"internal/cli -> internal/twitch/eventsub":      "T-132",
	"internal/cli -> internal/twitch/helix":         "T-132",
	"internal/cli -> internal/twitch/irc":           "T-132",
	"internal/config -> internal/theme":             "T-121",
	"internal/config -> internal/twitch":            "T-121",
	"internal/history -> database/sql":              "T-102",
	"internal/history -> internal/paths":            "T-102",
	"internal/history -> modernc.org/sqlite":        "T-102",
	"internal/producer -> internal/runtimeauth":     "T-110",
	"internal/producer -> internal/sendquota":       "T-110",
	"internal/runtimeauth -> internal/twitch/helix": "T-108",
	"internal/twitch -> internal/auth":              "T-120",

	// Allowed edges reaching SQLite only through history's T-102 entries (ADR 0011).
	"internal/history/replay -> internal/history": "T-102",
}

// knownTestViolations lists test-file edges that break testFileRules today.
var knownTestViolations = map[string]string{
	"internal/app (test) -> internal/twitch/helix":                 "T-178",
	"internal/render (test) -> github.com/gempir/go-twitch-irc/v4": "T-178",
	"internal/render (test) -> internal/twitch/irc":                "T-178",
}

// knownFlockSites lists files outside internal/privatefs that still take
// file locks themselves (ARCH-022).
var knownFlockSites = map[string]string{}
