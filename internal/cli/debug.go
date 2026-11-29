package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
)

type debugFlagOptions struct {
	enabled optionalBoolFlag
	path    string
}

func addDebugFlags(fs *flag.FlagSet, opts *debugFlagOptions) {
	fs.Var(&opts.enabled, "debug-log", "enable redacted structured debug logging")
	fs.StringVar(&opts.path, "debug-log-path", "", "debug log file path; defaults to the twi cache directory")
}

func applyDebugFlagOverrides(overrides *config.Overrides, opts debugFlagOptions) {
	if opts.enabled.set {
		overrides.DebugLogSet = true
		overrides.DebugLogEnabled = opts.enabled.value
	}
	if strings.TrimSpace(opts.path) != "" {
		overrides.DebugLogPath = opts.path
	}
}

// openDebugLogger maps config onto debuglog.Open: it picks the default path
// in the cache directory and the configured secrets to redact. The file
// policy itself lives in debuglog.OpenFile.
func openDebugLogger(cfg config.Config, environ []string) (debuglog.Logger, func(), error) {
	if !cfg.Debug.Enabled {
		return debuglog.Logger{}, func() {}, nil
	}
	path := strings.TrimSpace(cfg.Debug.LogPath)
	if path == "" {
		cacheDir, err := paths.FromEnviron(environ).CacheDir()
		if err != nil {
			return debuglog.Logger{}, func() {}, err
		}
		path = filepath.Join(cacheDir, "debug.log")
	}
	secrets := []secret.Secret{cfg.Twitch.OAuthToken, cfg.Twitch.RefreshToken, cfg.Twitch.ClientSecret}
	logger, closeLog, err := debuglog.Open(path, secrets, config.RedactDisplayValue)
	if err != nil {
		return logger, closeLog, err
	}
	logger.Log(context.Background(), "cli.debug_log.opened")
	return logger, closeLog, nil
}

// openDebugLoggerOrReport opens the debug logger for a command, reporting any
// failure to stderr. ok is false when the command should exit with status 1.
//
// The close function is returned for the caller to defer rather than deferred
// here: a defer runs when this function returns, which would close the log
// before the command had written anything to it.
func openDebugLoggerOrReport(cfg config.Config, environ []string, stderr io.Writer) (logger debuglog.Logger, closeLog func(), ok bool) {
	logger, closeLog, err := openDebugLogger(cfg, environ)
	if err != nil {
		fmt.Fprintf(stderr, "open debug log: %s\n", config.RedactDisplayValue(err.Error()))
		return logger, closeLog, false
	}
	return logger, closeLog, true
}
