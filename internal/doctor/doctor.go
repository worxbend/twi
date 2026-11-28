// Package doctor implements `twi doctor`: a read-only check of whether this
// machine is set up to run twi, and an explanation of anything that is not.
//
// It lives outside internal/app because it is not part of the terminal UI. It
// draws nothing, holds no shell state, and imports neither Bubble Tea nor
// lipgloss -- it reads configuration, credentials, the terminal environment
// and the filesystem, never writing to any of them, and returns a Report
// that the CLI prints. Keeping it in the UI package meant those 600 lines were
// rebuilt and reasoned about alongside chat rendering, and it was the only
// reason internal/app depended on internal/storage at all.
package doctor

import (
	"context"
	"os"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
)

type Status string

type Report struct {
	Checks []Check
}

type Check struct {
	Name   string
	Status Status
	Detail string
}

type Options struct {
	Environ           []string
	CacheDir          string
	ConfigLoadError   error
	ReachabilityProbe ReachabilityProbe
	TokenValidator    twitch.TokenValidator
}

type ReachabilityProbe func(context.Context) error

func Run(ctx context.Context, cfg config.Config) Report {
	return RunWithOptions(ctx, cfg, Options{
		Environ:           os.Environ(),
		ReachabilityProbe: ProbeTwitchIRCReachability,
	})
}

func RunWithOptions(ctx context.Context, cfg config.Config, opts Options) Report {
	if opts.Environ == nil {
		opts.Environ = os.Environ()
	}
	if opts.ReachabilityProbe == nil {
		opts.ReachabilityProbe = ProbeTwitchIRCReachability
	}

	env := checkEnv{cfg: cfg, opts: opts, vars: envMap(opts.Environ)}
	redactor := sensitiveRedactor(cfg)
	report := Report{Checks: make([]Check, 0, len(checks))}
	for _, run := range checks {
		check := run(ctx, env)
		check.Detail = redactor.RedactDisplay(check.Detail)
		report.Checks = append(report.Checks, check)
	}
	return report
}

func okCheck(name, detail string) Check {
	return Check{Name: name, Status: StatusOK, Detail: detail}
}

func warnCheck(name, detail string) Check {
	return Check{Name: name, Status: StatusWarn, Detail: detail}
}
