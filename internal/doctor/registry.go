package doctor

import (
	"context"
	"strings"

	"github.com/worxbend/twi/internal/config"
)

// checkEnv is what a check may read: the loaded config, the run's options
// with their defaults applied, and the environment as a map.
type checkEnv struct {
	cfg  config.Config
	opts Options
	vars map[string]string
}

// checker produces one line of the report.
type checker func(context.Context, checkEnv) Check

// checks is the report, in the order `twi doctor` prints it.
// TestReportCheckOrder pins that order.
var checks = []checker{
	func(_ context.Context, e checkEnv) Check { return buildCheck(e.opts.Build) },
	func(_ context.Context, e checkEnv) Check {
		return configPathCheck(e.cfg.Path, e.cfg.Warnings, e.opts.ConfigLoadError)
	},
	func(_ context.Context, e checkEnv) Check { return usernameCheck(e.cfg.Twitch.Username) },
	func(_ context.Context, e checkEnv) Check {
		return credentialCheck("oauth token", e.cfg.Twitch.OAuthToken.Present(), "live chat unavailable until "+envVars("twitch_oauth_token")+" is set")
	},
	func(_ context.Context, e checkEnv) Check {
		return credentialCheck("refresh token", e.cfg.Twitch.RefreshToken.Present(), "auth refresh unavailable until "+envVars("twitch_refresh_token")+" is set")
	},
	func(_ context.Context, e checkEnv) Check {
		return credentialCheck("client id", strings.TrimSpace(e.cfg.Twitch.ClientID) != "", "optional Helix/API features unavailable")
	},
	func(_ context.Context, e checkEnv) Check { return clientSecretCheck(e.cfg.Twitch) },
	func(_ context.Context, e checkEnv) Check { return channelsCheck(e.cfg.Chat.DefaultChannels) },
	func(ctx context.Context, e checkEnv) Check {
		return tokenValidationCheck(ctx, e.cfg, e.opts.TokenValidator)
	},
	func(ctx context.Context, e checkEnv) Check { return reachabilityCheck(ctx, e.opts.ReachabilityProbe) },
	func(_ context.Context, e checkEnv) Check { return terminalCheck(e.vars) },
	func(_ context.Context, e checkEnv) Check { return colorCheck(e.vars) },
	func(_ context.Context, e checkEnv) Check { return mouseCheck(e.vars) },
	func(_ context.Context, e checkEnv) Check { return cacheCheck(e.opts.CacheDir, e.opts.Environ) },
	func(_ context.Context, e checkEnv) Check {
		return legacyAssetCacheCheck(e.opts.CacheDir, e.opts.Environ)
	},
	func(_ context.Context, e checkEnv) Check {
		return debugLogCheck(e.cfg.Debug, e.opts.CacheDir, e.opts.Environ)
	},
	func(_ context.Context, e checkEnv) Check {
		return historyStoreCheck(e.opts.HistoryPath, e.opts.Environ)
	},
	func(_ context.Context, e checkEnv) Check { return featureModesCheck(e.cfg, e.opts.ThemeNames) },
	func(_ context.Context, e checkEnv) Check { return streamStatusCheck(e.cfg) },
}
