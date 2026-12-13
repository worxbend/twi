package cli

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

type dataOptions struct {
	account                                           string
	channels                                          parse.StringList
	configPath, format, diagnosticFormat, historyPath string
	quiet, json                                       bool
	connectTimeout                                    time.Duration
	// selected is the capture selection. validateDataOptions parses channels
	// once into it. History queries keep the canonical logins in channels.
	selected []twitch.Channel
}

func addDataFlags(fs *flag.FlagSet, o *dataOptions, history bool) {
	fs.Var(&o.channels, "channel", "channel login; repeatable")
	fs.Var(&o.channels, "t", "channel login; repeatable")
	fs.Var(parse.CSV(&o.channels), "channels", "comma-separated channels")
	fs.StringVar(&o.configPath, "config", "", "config path")
	fs.StringVar(&o.account, "account", "", "explicit named credential account")
	fs.StringVar(&o.format, "format", "jsonl", "jsonl or text")
	fs.StringVar(&o.diagnosticFormat, "diagnostic-format", "text", "text or jsonl diagnostics")
	fs.BoolVar(&o.json, "J", false, "JSONL output")
	fs.BoolVar(&o.quiet, "quiet", false, "suppress informational diagnostics")
	fs.BoolVar(&o.quiet, "q", false, "suppress informational diagnostics")
	fs.DurationVar(&o.connectTimeout, "connect-timeout", defaultConnectTimeout, "initial readiness timeout")
	if history {
		fs.StringVar(&o.historyPath, "history", "", "history database path")
	}
}
func validateDataOptions(o *dataOptions) error {
	if err := parse.ValidateAccount(o.account); err != nil {
		return err
	}
	channels, err := twitch.ParseChannels([]string(o.channels))
	if err != nil {
		return err
	}
	o.channels = twitch.ChannelLogins(channels)
	o.selected = channels
	if o.format != "jsonl" && o.format != "text" {
		return fmt.Errorf("format must be jsonl or text")
	}
	if o.json && o.format == "text" {
		return fmt.Errorf("-J conflicts with text output")
	}
	if o.diagnosticFormat != "jsonl" && o.diagnosticFormat != "text" {
		return fmt.Errorf("diagnostic-format must be jsonl or text")
	}
	if o.connectTimeout <= 0 {
		return fmt.Errorf("connect-timeout must be positive")
	}
	return nil
}
func dataDiagnostic(w io.Writer, o dataOptions, code string, err error) {
	if errors.Is(err, history.ErrStorageFull) {
		code = "storage_full"
	}
	message := parse.RedactErrorText(err.Error())
	if o.diagnosticFormat == "jsonl" {
		_ = json.NewEncoder(w).Encode(automation.Diagnostic{SchemaVersion: 1, Type: automation.RecordTypeDiagnostic, Code: code, Message: message})
	} else {
		_, _ = fmt.Fprintf(w, "%s: %s\n", code, message)
	}
}
func parseDataTime(value string, start time.Time) (time.Time, error) {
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
