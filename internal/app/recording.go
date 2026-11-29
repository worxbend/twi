package app

import tea "charm.land/bubbletea/v2"

// RecordingFailures is the part of a recorder the shell reads: terminal
// recording failures, shown in the status line. livechat.Recorder satisfies it.
type RecordingFailures interface {
	Errors() <-chan error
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
