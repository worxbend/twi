package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/automation"
)

// ChatRecorder receives observed events only. The caller owns its lifetime and
// final durable flush. Ready and Lost keep coverage aligned with transport health.
// Recorder health never reaches ConnectionState: the shell reads Errors.
type ChatRecorder interface {
	Submit(automation.Record) error
	// Errors reports terminal recording failures, including those passed to Fail.
	Errors() <-chan error
	// Ready begins coverage for one channel once the transport has joined it.
	Ready(ctx context.Context, channel string, at time.Time) error
	// Lost ends coverage for every channel.
	Lost(ctx context.Context, at time.Time) error
	// Loss records lost events between since and at while coverage stays open.
	Loss(ctx context.Context, since, at time.Time, lost uint64) error
	// ChannelLost ends coverage for one channel and leaves the others open.
	ChannelLost(ctx context.Context, channel string, at time.Time) error
	// Fail stops capture after an integration error. The error must surface
	// on Errors.
	Fail(err error)
}

type recorderErrorMsg struct{ err error }

func (m shellModel) nextRecorderErrorCommand() tea.Cmd {
	if m.recorder == nil || m.recorderError != nil {
		return nil
	}
	failures := m.recorder.Errors()
	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		select {
		case err, ok := <-failures:
			if !ok {
				return nil
			}
			return recorderErrorMsg{err: err}
		case <-lifetime.Done():
			return nil
		}
	}
}
