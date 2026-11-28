package cli

import (
	"sync"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/twitch"
)

// stubChatSource is an inert app.ChatSource. The CLI tests check which source
// reaches runLiveChat and that the CLI closes it; nothing flows through it.
type stubChatSource struct {
	messages  chan twitch.ChatMessage
	states    chan app.ConnectionState
	closeOnce sync.Once
}

var _ app.ChatSource = (*stubChatSource)(nil)

func newStubChatSource() *stubChatSource {
	return &stubChatSource{
		messages: make(chan twitch.ChatMessage, 1),
		states:   make(chan app.ConnectionState, 1),
	}
}

func (s *stubChatSource) Messages() <-chan twitch.ChatMessage { return s.messages }

func (s *stubChatSource) ConnectionStates() <-chan app.ConnectionState { return s.states }

// Close closes both streams once; later calls return nil, as a closed
// transport does.
func (s *stubChatSource) Close() error {
	s.closeOnce.Do(func() {
		close(s.messages)
		close(s.states)
	})
	return nil
}
