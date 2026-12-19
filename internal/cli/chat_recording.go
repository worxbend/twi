package cli

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

// historyBusyNotice is shown in the TUI status bar when automatic recording
// degrades to unrecorded because another writer holds the store lock.
const historyBusyNotice = "history recording disabled: store writer busy"

// chatRecordPlan describes whether and how a live `twi chat` run records to
// local history. explicit is true for `--record-history PATH` and false for
// config/env `record_history`.
type chatRecordPlan struct {
	enabled  bool
	explicit bool
	path     string // empty means the default history store
}

func resolveChatRecordPlan(cfg config.Config, opts chatOptions) chatRecordPlan {
	if opts.recordHistory != "" {
		return chatRecordPlan{enabled: true, explicit: true, path: opts.recordHistory}
	}
	if opts.noRecordHistory || !cfg.Chat.RecordHistory {
		return chatRecordPlan{}
	}
	return chatRecordPlan{enabled: true, path: strings.TrimSpace(cfg.Chat.HistoryPath)}
}

// openChatRecorder opens the history writer store for plan and starts a
// capture recorder with periodic retention maintenance over its stored policy.
// When plan is enabled by config (not explicit) and another writer already
// holds the store lock (history.ErrWriterBusy), it logs the skip, degrades to
// unrecorded, and returns a one-line status notice for the TUI.
func (d historyDeps) openChatRecorder(ctx context.Context, plan chatRecordPlan, channels []twitch.Channel, transport automation.Transport, logger debuglog.Logger) (recorder livechat.Recorder, notice string, closeRecorder func() error, err error) {
	noop := func() error { return nil }
	if !plan.enabled {
		return nil, "", noop, nil
	}
	store, err := d.openHistoryWriter(ctx, plan.path)
	if err != nil {
		if !plan.explicit && errors.Is(err, history.ErrWriterBusy) {
			logger.Log(ctx, "cli.chat.recording_skipped", slog.String("reason", "writer_busy"))
			return nil, historyBusyNotice, noop, nil
		}
		return nil, "", nil, err
	}
	policy, err := storedRetentionPolicy(ctx, store)
	if err != nil {
		return nil, "", nil, errors.Join(err, store.Close())
	}
	interval := d.maintenanceInterval
	if interval <= 0 {
		interval = recordMaintenanceInterval
	}
	rec, err := capture.Open(ctx, store, channels, transport, capture.Options{
		SessionPrefix:       history.TUISessionPrefix,
		AllowEmptySelection: transport == automation.TransportIRC,
		Maintenance:         &capture.Maintenance{Store: store, Retention: policy, Interval: interval},
	})
	if err != nil {
		return nil, "", nil, errors.Join(err, store.Close())
	}
	return rec, "", func() error { return errors.Join(rec.Close(), store.Close()) }, nil
}

// storedRetentionPolicy reads the store's configured retention age and byte
// budget, falling back to history defaults when either is unset.
func storedRetentionPolicy(ctx context.Context, store HistoryWriteStore) (history.Retention, error) {
	status, err := store.Status(ctx)
	if err != nil {
		return history.Retention{}, err
	}
	age := history.DefaultRetentionAge
	if status.RetentionAge != "" {
		if parsed, parseErr := time.ParseDuration(status.RetentionAge); parseErr == nil && parsed > 0 {
			age = parsed
		}
	}
	maxBytes := status.MaxBytes
	if maxBytes <= 0 {
		maxBytes = history.DefaultMaxBytes
	}
	return history.Retention{Age: age, MaxBytes: maxBytes}, nil
}
