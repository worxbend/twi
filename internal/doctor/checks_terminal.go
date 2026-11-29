package doctor

import "strings"

// termEnvVar names the environment variable the terminal checks read.
const termEnvVar = "TERM"

func terminalCheck(env map[string]string) Check {
	const name = "terminal"
	term := env[termEnvVar]
	switch {
	case term == "":
		return warnCheck(name, "TERM missing; terminal capability detection is limited")
	case term == "dumb":
		return warnCheck(name, "TERM=dumb; rich TUI features may be unavailable")
	default:
		return okCheck(name, "TERM="+term)
	}
}

func colorCheck(env map[string]string) Check {
	const name = "terminal color"
	term := env[termEnvVar]
	colorTerm := strings.ToLower(env["COLORTERM"])
	switch {
	case strings.Contains(colorTerm, "truecolor"), strings.Contains(colorTerm, "24bit"):
		return okCheck(name, "true-color signal via COLORTERM")
	case strings.Contains(term, "truecolor"), strings.Contains(term, "24bit"), strings.Contains(term, "direct"):
		return okCheck(name, "true-color signal via TERM")
	case strings.Contains(term, "256color"):
		return okCheck(name, "256-color signal via TERM")
	default:
		return warnCheck(name, "no true-color or 256-color signal; colors will use conservative fallbacks")
	}
}

func mouseCheck(env map[string]string) Check {
	term := env[termEnvVar]
	if term == "" || term == "dumb" {
		return warnCheck("terminal mouse", "mouse support unknown; keyboard controls remain primary")
	}
	return okCheck("terminal mouse", "terminal advertises interactive capabilities; mouse behavior remains optional")
}

// envMap indexes environ for the terminal checks. Unlike config's applyEnv,
// it keeps blank values: TERM= is a terminal that says nothing about itself,
// which those checks report, while a blank setting variable is skipped so it
// cannot clear a configured value. Sharing one parser would lose one of the
// two meanings.
func envMap(environ []string) map[string]string {
	env := make(map[string]string, len(environ))
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	return env
}
