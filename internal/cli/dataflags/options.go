package dataflags

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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
	fs.Var(&o.Channels, "channel", "channel login; repeatable")
	fs.Var(&o.Channels, "t", "channel login; repeatable")
	fs.Var(parse.CSV(&o.Channels), "channels", "comma-separated channels")
	fs.StringVar(&o.ConfigPath, "config", "", "config path")
	fs.StringVar(&o.Account, "account", "", "explicit named credential account")
	fs.StringVar(&o.Format, "format", "jsonl", "jsonl or text")
	fs.StringVar(&o.DiagnosticFormat, "diagnostic-format", "text", "text or jsonl diagnostics")
	fs.BoolVar(&o.JSON, "J", false, "JSONL output")
	fs.BoolVar(&o.Quiet, "quiet", false, "suppress informational diagnostics")
	fs.BoolVar(&o.Quiet, "q", false, "suppress informational diagnostics")
	fs.DurationVar(&o.ConnectTimeout, "connect-timeout", DefaultConnectTimeout, "initial readiness timeout")
	if history {
		fs.StringVar(&o.HistoryPath, "history", "", "history database path")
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
