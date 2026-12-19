package dataflags

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

// Defaults the data commands share; flag help prints them. History retention
// uses history.DefaultRetentionAge.
const (
	DefaultConnectTimeout = 30 * time.Second
	// DefaultHistoryBudget is history.DefaultMaxBytes as a --max-bytes value.
	DefaultHistoryBudget = "1GiB"
)

// Options are the flags every data command shares.
type Options struct {
	Account                                           string
	Channels                                          parse.StringList
	ConfigPath, Format, DiagnosticFormat, HistoryPath string
	Quiet, JSON                                       bool
	ConnectTimeout                                    time.Duration
	// Selected is the capture selection. Validate parses Channels once
	// into it. History queries keep the canonical logins in Channels.
	Selected []twitch.Channel
}

// AddFlags registers o's flags on fs; history adds --history.
func AddFlags(fs *flag.FlagSet, o *Options, history bool) {
	fs.Var(&o.Channels, "channel", "channel `login`, # optional; repeatable, duplicates dropped")
	fs.Var(&o.Channels, "t", "channel `login`, # optional; repeatable, duplicates dropped")
	fs.Var(parse.CSV(&o.Channels), "channels", "comma-separated channel `logins`; adds to --channel")
	fs.StringVar(&o.ConfigPath, "config", "", "config file `path`")
	fs.StringVar(&o.Account, "account", "", "credential account `name`; never falls back to the default account")
	fs.StringVar(&o.Format, "format", "jsonl", "stdout format: jsonl or text, whatever the terminal")
	fs.StringVar(&o.DiagnosticFormat, "diagnostic-format", "text", "stderr diagnostic format: text or jsonl")
	fs.BoolVar(&o.JSON, "J", false, "same as --format jsonl; conflicts with --format text")
	fs.BoolVar(&o.Quiet, "quiet", false, "suppress informational diagnostics, never records or errors")
	fs.BoolVar(&o.Quiet, "q", false, "suppress informational diagnostics, never records or errors")
	fs.DurationVar(&o.ConnectTimeout, "connect-timeout", DefaultConnectTimeout, "time allowed to connect and join every channel before exit 4; not the command lifetime")
	if history {
		fs.StringVar(&o.HistoryPath, "history", "", "history database `path`; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi")
	}
}

// Validate checks o after parsing and canonicalises its channels.
func Validate(o *Options) error {
	if err := parse.ValidateAccount(o.Account); err != nil {
		return err
	}
	channels, err := twitch.ParseChannels([]string(o.Channels))
	if err != nil {
		return err
	}
	o.Channels = twitch.ChannelLogins(channels)
	o.Selected = channels
	if o.Format != "jsonl" && o.Format != "text" {
		return fmt.Errorf("format must be jsonl or text")
	}
	if o.JSON && o.Format == "text" {
		return fmt.Errorf("-J conflicts with text output")
	}
	if o.DiagnosticFormat != "jsonl" && o.DiagnosticFormat != "text" {
		return fmt.Errorf("diagnostic-format must be jsonl or text")
	}
	if o.ConnectTimeout <= 0 {
		return fmt.Errorf("connect-timeout must be positive")
	}
	return nil
}

// Diagnostic writes err under code to w in o's diagnostic format. A full
// history store is storage_full whatever code the caller chose.
func Diagnostic(w io.Writer, o Options, code string, err error) {
	if errors.Is(err, history.ErrStorageFull) {
		code = "storage_full"
	}
	message := parse.RedactErrorText(err.Error())
	if o.DiagnosticFormat == "jsonl" {
		_ = json.NewEncoder(w).Encode(automation.Diagnostic{SchemaVersion: 1, Type: automation.RecordTypeDiagnostic, Code: code, Message: message})
	} else {
		_, _ = fmt.Fprintf(w, "%s: %s\n", code, message)
	}
}

// ParseAuthor validates and canonicalises a Twitch author login: surrounding
// whitespace and an optional leading @ are stripped, case is folded, and the
// login must match Twitch's login syntax.
func ParseAuthor(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", errors.New("invalid author login")
	}
	if rest, ok := strings.CutPrefix(trimmed, "@"); ok {
		if rest == "" || strings.TrimSpace(rest) != rest || strings.HasPrefix(rest, "#") {
			return "", errors.New("invalid author login")
		}
		trimmed = rest
	}
	channel, err := twitch.ParseChannel(trimmed)
	if err != nil {
		return "", errors.New("invalid author login")
	}
	return channel.String(), nil
}

// ParseTime reads a --since or --until value: now, a positive duration
// before start, or an RFC 3339 time.
func ParseTime(value string, start time.Time) (time.Time, error) {
	if value == "now" {
		return start, nil
	}
	if d, e := time.ParseDuration(value); e == nil {
		if d <= 0 {
			return time.Time{}, fmt.Errorf("relative time must be positive")
		}
		return start.Add(-d), nil
	}
	t, e := time.Parse(time.RFC3339Nano, value)
	if e != nil {
		return t, fmt.Errorf("time must be RFC3339, now, or a positive duration")
	}
	return t, nil
}
