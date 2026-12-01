package cli

import (
	"flag"
	"io"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
)

type stringList = parse.StringList
type debugFlagOptions = parse.DebugFlags

var (
	errHelp  = parse.ErrHelp
	errUsage = parse.ErrUsage
)

func parseFlags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	return parse.Flags(fs, args, stdout, stderr)
}

func parseExit(err error) exitCode { return parse.Exit(err) }

func addConfigFlag(fs *flag.FlagSet, dst *string) { parse.AddConfig(fs, dst) }

func parseConfigPathFlag(name string, args []string, stdout, stderr io.Writer) (string, error) {
	return parse.ConfigPath(name, args, stdout, stderr)
}

func loadConfigOrReport(environ []string, cfgPath string, stderr io.Writer) (config.Config, bool) {
	return parse.LoadConfig(environ, cfgPath, stderr)
}

func loadSessionConfigOrReport(environ []string, overrides config.Overrides, stderr io.Writer) (config.Config, bool) {
	return parse.LoadSession(environ, overrides, stderr)
}

func reportLoadConfigError(stderr io.Writer, err error) { parse.ReportConfigError(stderr, err) }

func withDiagnosticWarnings(cfg config.Config, diagnostics []config.Diagnostic) config.Config {
	return parse.WithDiagnosticWarnings(cfg, diagnostics)
}

func withThemeColorWarnings(cfg config.Config) config.Config {
	return parse.WithThemeColorWarnings(cfg)
}

func channelKeys(channels []string) []string { return parse.ChannelKeys(channels) }

func channelListFlag(dst *[]string) flag.Value { return parse.ChannelList(dst) }

func csvChannels(dst *stringList) flag.Value { return parse.CSV(dst) }

func addDebugFlags(fs *flag.FlagSet, opts *debugFlagOptions) { parse.AddDebug(fs, opts) }

func applyDebugFlagOverrides(overrides *config.Overrides, opts debugFlagOptions) {
	parse.ApplyDebug(overrides, opts)
}

func openDebugLoggerOrReport(cfg config.Config, environ []string, stderr io.Writer) (debuglog.Logger, func(), bool) {
	return parse.OpenDebug(cfg, environ, stderr)
}

func validateAccount(name string) error { return parse.ValidateAccount(name) }
