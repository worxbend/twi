package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// configFlagUsage is the shared --config flag description, registered
// identically by every subcommand through addConfigFlag.
const configFlagUsage = "config file path"

func addConfigFlag(fs *flag.FlagSet, dst *string) {
	fs.StringVar(dst, "config", "", configFlagUsage)
}

// errHelp is what a parse helper returns once it has printed the help text
// to stdout; the command then exits 0.
var errHelp = errors.New("help requested")

// errUsage is what a parse helper returns once it has reported a usage
// error on stderr.
var errUsage = errors.New("usage error")

// parseExit is the exit code for a parse helper's error: 0 after help, and
// a usage error otherwise.
func parseExit(err error) exitCode {
	if errors.Is(err, errHelp) {
		return exitOK
	}
	return exitUsage
}

// parseFlags parses args into fs and puts each outcome on its stream: help
// goes to stdout and returns errHelp; a flag error goes to stderr with the
// usage after it and is returned. fs writes to stderr afterwards, so a
// caller's later fs.Usage call reports a usage error.
func parseFlags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	var parseOutput bytes.Buffer
	fs.SetOutput(&parseOutput)
	err := fs.Parse(args)
	fs.SetOutput(stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		_, _ = io.Copy(stdout, &parseOutput)
		return errHelp
	case err != nil:
		_, _ = io.Copy(stderr, &parseOutput)
		return err
	}
	return nil
}

// parseConfigPathFlag parses args with a flag set carrying only --config,
// which is all the read-only config and profile subcommands accept.
func parseConfigPathFlag(name string, args []string, stdout, stderr io.Writer) (string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	var cfgPath string
	addConfigFlag(fs, &cfgPath)
	if err := parseFlags(fs, args, stdout, stderr); err != nil {
		return "", err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional arguments")
		return "", errUsage
	}
	return cfgPath, nil
}

// loadConfigOrReport loads the env-merged config for a read-only subcommand,
// reporting a load failure to stderr.
func loadConfigOrReport(environ []string, cfgPath string, stderr io.Writer) (config.Config, bool) {
	cfg, err := config.Load(environ, config.Overrides{ConfigPath: cfgPath})
	if err != nil {
		reportLoadConfigError(stderr, err)
		return config.Config{}, false
	}
	return cfg, true
}

func reportLoadConfigError(stderr io.Writer, err error) {
	fmt.Fprintf(stderr, "load config: %s\n", config.RedactDisplayValue(err.Error()))
}

// parseChannelList is the channel-list rule of chat and setup: trim each value
// and drop its "#", skip blank entries, and require a Twitch login for the
// rest, which keep their spelling and order. A repeat by twitch.ChannelKey is
// dropped, so the first spelling wins. The error is invalidChannelError.
func parseChannelList(values []string) ([]string, error) {
	normalized := twitch.NormalizeChannels(values)
	channels := make([]string, 0, len(normalized))
	seen := make(map[string]bool, len(normalized))
	for _, channel := range normalized {
		if _, err := twitch.ParseChannel(channel); err != nil {
			return nil, invalidChannelError{channel: channel}
		}
		if key := twitch.ChannelKey(channel); !seen[key] {
			seen[key] = true
			channels = append(channels, channel)
		}
	}
	return channels, nil
}

// invalidChannelError reports the first entry of a channel list that is not
// a Twitch login. It reads as twitch.ErrInvalidChannel, so a flag error keeps
// its text, and carries the entry for the setup messages that name it.
type invalidChannelError struct{ channel string }

func (e invalidChannelError) Error() string { return twitch.ErrInvalidChannel.Error() }
func (e invalidChannelError) Unwrap() error { return twitch.ErrInvalidChannel }

// channelListFlag is the --channel and --channels value of chat and setup.
// Set accepts one channel or a comma-separated list, so both flags can share
// one destination. Both may be repeated, and both append rather than replace.
type channelListFlag struct{ dst *[]string }

func (f channelListFlag) String() string {
	if f.dst == nil {
		return ""
	}
	return strings.Join(*f.dst, ",")
}

// Set appends the channels of value dst lacks by twitch.ChannelKey; the first spelling wins.
func (f channelListFlag) Set(value string) error {
	channels, err := parseChannelList(strings.Split(value, ","))
	if err != nil {
		return err
	}
	if len(channels) == 0 {
		return errors.New("channel cannot be empty")
	}
	for _, channel := range channels {
		key := twitch.ChannelKey(channel)
		if !slices.ContainsFunc(*f.dst, func(held string) bool { return twitch.ChannelKey(held) == key }) {
			*f.dst = append(*f.dst, channel)
		}
	}
	return nil
}

func channelKeys(channels []string) []string {
	keys := make([]string, len(channels))
	for i, c := range channels {
		keys[i] = twitch.ChannelKey(c)
	}
	return keys
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

type csvChannels struct{ channels *stringList }

func (c csvChannels) String() string {
	if c.channels == nil {
		return ""
	}
	return c.channels.String()
}
func (c csvChannels) Set(value string) error {
	*c.channels = append(*c.channels, strings.Split(value, ",")...)
	return nil
}

type optionalTextFlag struct {
	value string
	set   bool
}

func (f *optionalTextFlag) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("value cannot be empty")
	}
	f.value = value
	f.set = true
	return nil
}

func (f *optionalTextFlag) String() string {
	return f.value
}

type optionalBoolFlag struct {
	value bool
	set   bool
}

func (f *optionalBoolFlag) Set(value string) error {
	parsed, err := strconv.ParseBool(strings.TrimSpace(value))
	if err != nil {
		return err
	}
	f.value = parsed
	f.set = true
	return nil
}

func (f *optionalBoolFlag) String() string {
	if !f.set {
		return ""
	}
	return strconv.FormatBool(f.value)
}

func (f *optionalBoolFlag) IsBoolFlag() bool {
	return true
}

type enumFlag struct {
	name    string
	allowed []string
	value   string
	set     bool
}

func newEnumFlag(name string, allowed []string) enumFlag {
	return enumFlag{name: name, allowed: allowed}
}

func (f *enumFlag) Set(value string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if !slices.Contains(f.allowed, value) {
		return fmt.Errorf("%s must be one of: %s", f.name, strings.Join(f.allowed, ", "))
	}
	f.value = value
	f.set = true
	return nil
}

func (f *enumFlag) String() string {
	return f.value
}

// rejectPositionalArgs reports and rejects leftover positional arguments,
// which neither `twi login` nor `twi setup` accepts.
func rejectPositionalArgs(fs *flag.FlagSet, command string, stderr io.Writer) bool {
	if fs.NArg() == 0 {
		return false
	}
	fmt.Fprintf(stderr, "unexpected %s argument %q\n\n", command, fs.Arg(0))
	fs.Usage()
	return true
}
