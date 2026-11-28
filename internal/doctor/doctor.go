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

	env := envMap(opts.Environ)
	checks := []Check{
		configPathCheck(cfg.Path, cfg.Warnings, opts.ConfigLoadError),
		usernameCheck(cfg.Twitch.Username),
		credentialCheck("oauth token", cfg.Twitch.OAuthToken, "live chat unavailable until TWI_TWITCH_OAUTH_TOKEN or TWITCH_ACCESS_TOKEN is set"),
		credentialCheck("refresh token", cfg.Twitch.RefreshToken, "auth refresh unavailable until TWI_TWITCH_REFRESH_TOKEN or TWITCH_REFRESH_TOKEN is set"),
		credentialCheck("client id", cfg.Twitch.ClientID, "optional Helix/API features unavailable"),
		clientSecretCheck(cfg.Twitch),
		channelsCheck(cfg.DefaultChannels),
		tokenValidationCheck(ctx, cfg, opts.TokenValidator),
		reachabilityCheck(ctx, opts.ReachabilityProbe),
		terminalCheck(env),
		colorCheck(env),
		mouseCheck(env),
		cacheCheck(opts.CacheDir),
		legacyAssetCacheCheck(opts.CacheDir),
		featureModesCheck(cfg.Features),
		streamStatusCheck(cfg),
	}

	redactor := sensitiveRedactor(cfg)
	for i := range checks {
		checks[i].Detail = redactor.RedactDisplay(checks[i].Detail)
	}
	return Report{Checks: checks}
}

func okCheck(name, detail string) Check {
	return Check{Name: name, Status: StatusOK, Detail: detail}
}

func warnCheck(name, detail string) Check {
	return Check{Name: name, Status: StatusWarn, Detail: detail}
}
