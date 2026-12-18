package cli

import (
	"errors"
	"flag"
	"io"
	"strconv"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

type historySelection struct {
	source     string
	offset     string
	since      string
	until      string
	timeField  string
	after      string
	cursorFile string
	last       int
	follow     bool
	exit       bool
	historical bool
}

type streamLimits struct {
	count    int
	duration time.Duration
	idle     time.Duration
}

type consumeOptions struct {
	dataOptions
	historySelection
	streamLimits
	events       string
	transport    automation.Transport
	allowPartial bool
	textOnly     bool
}

func addConsumeFlags(fs *flag.FlagSet, o *consumeOptions) {
	dataflags.AddFlags(fs, &o.dataOptions, true)
	fs.StringVar(&o.source, "source", "auto", "auto (history with a history selector, else live), live, or history")
	fs.StringVar(&o.offset, "offset", "", "history start `position`: beginning, end, or -N for the last N messages per channel")
	fs.StringVar(&o.offset, "o", "", "history start `position`: beginning, end, or -N for the last N messages per channel")
	fs.IntVar(&o.last, "last", 0, "last `N` messages per channel, as --offset -N")
	fs.StringVar(&o.since, "since", "", "inclusive start `time`: RFC3339, now, or a duration before now such as 10m")
	fs.StringVar(&o.until, "until", "", "exclusive end `time`, as --since; needs --since or --offset beginning")
	fs.StringVar(&o.timeField, "time-field", "event", "timestamp --since and --until compare: event or received")
	fs.StringVar(&o.after, "after", "", "start after this opaque history `cursor`; excludes --cursor-file")
	fs.StringVar(&o.cursorFile, "cursor-file", "", "resume from and checkpoint to this `path`; first use needs a start selector")
	fs.BoolVar(&o.follow, "follow", false, "keep reading recorded messages after the history snapshot")
	fs.BoolVar(&o.follow, "f", false, "keep reading recorded messages after the history snapshot")
	fs.BoolVar(&o.exit, "exit", false, "exit at the end of the history snapshot, the default for a history read")
	fs.BoolVar(&o.exit, "e", false, "exit at the end of the history snapshot, the default for a history read")
	fs.IntVar(&o.count, "count", 0, "stop after `N` emitted records in total, not per channel")
	fs.IntVar(&o.count, "c", 0, "stop after `N` emitted records in total, not per channel")
	fs.DurationVar(&o.duration, "duration", 0, "maximum command lifetime, not a history lookback")
	fs.DurationVar(&o.idle, "idle-timeout", 0, "stop after this long without an emitted record; keepalives do not count")
	fs.BoolVar(&o.allowPartial, "allow-partial", false, "accept known capture gaps with stderr warnings instead of exit 6")
	fs.StringVar(&o.events, "events", "messages", "messages, or all to add notice, user_notice and moderation records")
	fs.BoolVar(&o.textOnly, "text-only", false, "print message bodies only; needs --format text and --events messages")
	fs.StringVar((*string)(&o.transport), "transport", string(automation.TransportIRC), "live reader transport: irc or eventsub")
}

// parseConsume parses the `twi consume` command line. It reports help and
// flag syntax errors itself; the caller reports any other error.
func parseConsume(args []string, stdout, stderr io.Writer) (consumeOptions, error) {
	o := consumeOptions{}
	fs := flag.NewFlagSet("consume", flag.ContinueOnError)
	parse.SetUsage(fs, consumeSynopsis)
	addConsumeFlags(fs, &o)
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return o, parseConsumeFlagError(err)
	}
	if err := validateConsumeOptions(fs, &o); err != nil {
		return o, err
	}
	return o, nil
}

func validateConsumeOptions(fs *flag.FlagSet, o *consumeOptions) error {
	if err := dataflags.Validate(&o.dataOptions); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if len(o.Channels) == 0 {
		return errors.New("explicit channels required")
	}
	selected := countStartSelectors(o.historySelection)
	if selected > 1 {
		return errors.New("start selectors are mutually exclusive")
	}
	if err := validateConsumeLimits(fs, *o); err != nil {
		return err
	}
	if err := validateConsumeHistory(o, selected); err != nil {
		return err
	}
	return validateConsumeOutput(*o)
}

func countStartSelectors(s historySelection) int {
	selected := 0
	for _, v := range []string{s.offset, s.since, s.after} {
		if v != "" {
			selected++
		}
	}
	if s.last != 0 {
		selected++
	}
	return selected
}

func validateConsumeLimits(fs *flag.FlagSet, o consumeOptions) error {
	if o.last < 0 || o.count < 0 || o.duration < 0 || o.idle < 0 {
		return errors.New("counts and durations must be positive")
	}
	var invalidPositive bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "last", "count", "c":
			v, _ := strconv.Atoi(f.Value.String())
			invalidPositive = invalidPositive || v <= 0
		case "duration", "idle-timeout":
			v, _ := time.ParseDuration(f.Value.String())
			invalidPositive = invalidPositive || v <= 0
		}
	})
	if invalidPositive {
		return errors.New("explicit counts and durations must be positive")
	}
	return nil
}

func validateConsumeHistory(o *consumeOptions, selected int) error {
	if o.offset != "" && o.offset != "beginning" && o.offset != "end" {
		n, err := strconv.Atoi(o.offset)
		if err != nil || n >= 0 {
			return errors.New("offset must be beginning, end, or -N")
		}
		if -n <= 0 {
			return errors.New("negative offset is out of range")
		}
		o.last = -n
	}
	if o.source != "auto" && o.source != "live" && o.source != "history" {
		return errors.New("invalid source")
	}
	o.historical = selected > 0 || o.cursorFile != "" || o.source == "history"
	if o.source == "live" && o.historical {
		return errors.New("live source rejects historical selectors")
	}
	if o.source == "history" && selected == 0 && o.cursorFile == "" {
		return errors.New("history requires an initial selector or cursor file")
	}
	if o.until != "" && (o.since == "" && o.offset != "beginning" || o.last > 0 || o.after != "" || o.cursorFile != "") {
		return errors.New("until requires since or beginning")
	}
	if o.after != "" && o.cursorFile != "" {
		return errors.New("after conflicts with cursor-file")
	}
	if o.follow && o.exit {
		return errors.New("follow conflicts with exit")
	}
	if o.exit && !o.historical {
		return errors.New("exit requires historical selection")
	}
	if !o.historical && o.HistoryPath != "" {
		return errors.New("history path requires historical selection")
	}
	if _, err := history.ParseTimeField(o.timeField); err != nil {
		return errors.New("time-field must be event or received")
	}
	return nil
}

func validateConsumeOutput(o consumeOptions) error {
	if o.events != "messages" && o.events != "all" {
		return errors.New("events must be messages or all")
	}
	if o.textOnly && (o.Format != "text" || o.events != "messages") {
		return errors.New("text-only requires text message output")
	}
	if !o.transport.IsReader() {
		return errors.New("invalid transport")
	}
	if !o.historical && (len(o.Channels) > twitch.MaxJoinedChannels || (o.transport == automation.TransportEventSub && len(o.Channels) > twitch.MaxEventSubReadChannels)) {
		return errors.New("too many selected channels for reader transport")
	}
	return nil
}

func parseConsumeFlagError(err error) error {
	if errors.Is(err, parse.ErrHelp) {
		return parse.ErrHelp
	}
	return parse.ErrUsage
}
