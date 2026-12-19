package parse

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
// identically by every subcommand through AddConfig.
const configFlagUsage = "config file `path`"

// AddConfig registers the shared --config flag on fs, storing the path in dst.
func AddConfig(fs *flag.FlagSet, dst *string) {
	fs.StringVar(dst, "config", "", configFlagUsage)
}

// SetUsage makes fs's help "Usage: twi <synopsis>" followed by its flags,
// the header every twi command's help starts with. Without it, package flag
// prints "Usage of <name>:".
func SetUsage(fs *flag.FlagSet, synopsis string) {
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: twi %s\n", synopsis)
		fs.PrintDefaults()
	}
}

// IsHelp reports whether arg is --help or -h, the help request of a command
// that reads its arguments without a FlagSet.
func IsHelp(arg string) bool { return arg == "--help" || arg == "-h" }

// ErrHelp is what a parse helper returns once it has printed the help text
// to stdout; the command then exits 0.
var ErrHelp = errors.New("help requested")

// ErrUsage is what a parse helper returns once it has reported a usage
// error on stderr.
var ErrUsage = errors.New("usage error")

// Exit is the exit code for a parse helper's error: 0 after help, and
// a usage error otherwise.
func Exit(err error) Code {
	if errors.Is(err, ErrHelp) {
		return OK
	}
	return Usage
}

// Flags parses args into fs and puts each outcome on its stream: help
// goes to stdout and returns ErrHelp; a flag error goes to stderr with the
// usage after it and is returned. fs writes to stderr afterwards, so a
// caller's later fs.Usage call reports a usage error.
func Flags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	var parseOutput bytes.Buffer
	fs.SetOutput(&parseOutput)
	err := fs.Parse(args)
	fs.SetOutput(stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		_, _ = io.Copy(stdout, &parseOutput)
		return ErrHelp
	case err != nil:
		_, _ = io.Copy(stderr, &parseOutput)
		return err
	}
	return nil
}

// ConfigPath parses args with a flag set carrying only --config,
// which is all the read-only config and profile subcommands accept. name is
// the command line after "twi", such as "config show".
func ConfigPath(name string, args []string, stdout, stderr io.Writer) (string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	SetUsage(fs, name+" [--config path]")
	var cfgPath string
	AddConfig(fs, &cfgPath)
	if err := Flags(fs, args, stdout, stderr); err != nil {
		return "", err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional arguments")
		return "", ErrUsage
	}
	return cfgPath, nil
}

// LoadConfig loads the env-merged config for a read-only subcommand,
// reporting a load failure to stderr.
func LoadConfig(environ []string, cfgPath string, stderr io.Writer) (config.Config, bool) {
	cfg, err := config.Load(environ, config.Overrides{ConfigPath: cfgPath})
	if err != nil {
		ReportConfigError(stderr, err)
		return config.Config{}, false
	}
	return cfg, true
}

func ReportConfigError(stderr io.Writer, err error) {
	fmt.Fprintf(stderr, "load config: %s\n", config.RedactDisplayValue(err.Error()))
}

// ParseChannels is the channel-list rule of chat and setup: trim each value
// and drop its "#", skip blank entries, and require a Twitch login for the
// rest, which keep their spelling and order. A repeat by twitch.ChannelKey is
// dropped, so the first spelling wins. The error is InvalidChannelError.
func ParseChannels(values []string) ([]string, error) {
	normalized := twitch.NormalizeChannels(values)
	channels := make([]string, 0, len(normalized))
	seen := make(map[string]bool, len(normalized))
	for _, channel := range normalized {
		if _, err := twitch.ParseChannel(channel); err != nil {
			return nil, InvalidChannelError{channel: channel}
		}
		if key := twitch.ChannelKey(channel); !seen[key] {
			seen[key] = true
			channels = append(channels, channel)
		}
	}
	return channels, nil
}

// InvalidChannelError reports the first entry of a channel list that is not
// a Twitch login. It reads as twitch.ErrInvalidChannel, so a flag error keeps
// its text, and carries the entry for the setup messages that name it.
type InvalidChannelError struct{ channel string }

func (e InvalidChannelError) Error() string { return twitch.ErrInvalidChannel.Error() }
func (e InvalidChannelError) Unwrap() error { return twitch.ErrInvalidChannel }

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
	channels, err := ParseChannels(strings.Split(value, ","))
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

func ChannelKeys(channels []string) []string {
	keys := make([]string, len(channels))
	for i, c := range channels {
		keys[i] = twitch.ChannelKey(c)
	}
	return keys
}

type StringList []string

func (s *StringList) String() string     { return strings.Join(*s, ",") }
func (s *StringList) Set(v string) error { *s = append(*s, v); return nil }

type csvChannels struct{ channels *StringList }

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

type OptionalText struct {
	value string
	set   bool
}

func (f *OptionalText) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("value cannot be empty")
	}
	f.value = value
	f.set = true
	return nil
}

func (f *OptionalText) String() string {
	return f.value
}

type OptionalBool struct {
	value bool
	set   bool
}

func (f *OptionalBool) Set(value string) error {
	parsed, err := strconv.ParseBool(strings.TrimSpace(value))
	if err != nil {
		return err
	}
	f.value = parsed
	f.set = true
	return nil
}

func (f *OptionalBool) String() string {
	if !f.set {
		return ""
	}
	return strconv.FormatBool(f.value)
}

func (f *OptionalBool) IsBoolFlag() bool {
	return true
}

type Enum struct {
	name    string
	allowed []string
	value   string
	set     bool
}

func NewEnum(name string, allowed []string) Enum {
	return Enum{name: name, allowed: allowed}
}

func (f *Enum) Set(value string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if !slices.Contains(f.allowed, value) {
		return fmt.Errorf("%s must be one of: %s", f.name, strings.Join(f.allowed, ", "))
	}
	f.value = value
	f.set = true
	return nil
}

func (f *Enum) String() string {
	return f.value
}

// RejectArgs reports and rejects leftover positional arguments,
// which neither `twi login` nor `twi setup` accepts.
func RejectArgs(fs *flag.FlagSet, command string, stderr io.Writer) bool {
	if fs.NArg() == 0 {
		return false
	}
	fmt.Fprintf(stderr, "unexpected %s argument %q\n\n", command, fs.Arg(0))
	fs.Usage()
	return true
}

// Channel reports the list entry that is not a Twitch login.
func (e InvalidChannelError) Channel() string { return e.channel }

// ChannelList is the --channel and --channels flag value. Set appends.
func ChannelList(dst *[]string) flag.Value { return channelListFlag{dst} }

// CSV appends comma-separated values to dst.
func CSV(dst *StringList) flag.Value { return csvChannels{channels: dst} }

// IsSet reports whether the flag was present on the command line.
func (f OptionalText) IsSet() bool { return f.set }

// Value is the text the flag accepted.
func (f OptionalText) Value() string { return f.value }

// IsSet reports whether the flag was present on the command line.
func (f OptionalBool) IsSet() bool { return f.set }

// Value is the boolean the flag accepted.
func (f OptionalBool) Value() bool { return f.value }

// IsSet reports whether the flag was present on the command line.
func (f Enum) IsSet() bool { return f.set }

// Value is the accepted enumeration value.
func (f Enum) Value() string { return f.value }
