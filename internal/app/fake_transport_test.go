package app

import (
	"context"
	"errors"
	"sync"

	"github.com/worxbend/twi/internal/twitch"
)

type fakeTwitchTransport struct {
	events chan twitch.Event

	mu        sync.Mutex
	connected bool
	closed    bool
	sendErr   error
	sends     []SendRequest
	replies   []SendRequest
	joined    []string
	departed  []string
}

// Join and Depart make the fake a twitch.ChannelJoiner, which is what
// LiveChatClient replays runtime channel changes through after a reconnect.
func (t *fakeTwitchTransport) Join(_ context.Context, channels ...string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.joined = append(t.joined, channels...)
	return nil
}

func (t *fakeTwitchTransport) Depart(_ context.Context, channel string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.departed = append(t.departed, channel)
	return nil
}

func (t *fakeTwitchTransport) joinedChannels() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.joined...)
}

func (t *fakeTwitchTransport) departedChannels() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.departed...)
}

func newFakeTwitchTransport(buffer int) *fakeTwitchTransport {
	return &fakeTwitchTransport{events: make(chan twitch.Event, buffer)}
}

func (t *fakeTwitchTransport) Connect(context.Context) (<-chan twitch.Event, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.connected = true
	return t.events, nil
}

func (t *fakeTwitchTransport) Send(_ context.Context, message twitch.OutboundMessage) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	req := SendRequest{
		Channel:          message.Channel,
		Text:             message.Text,
		ReplyToMessageID: message.ReplyToMessageID,
		Action:           message.Action,
	}
	if message.ReplyToMessageID != "" {
		t.replies = append(t.replies, req)
	} else {
		t.sends = append(t.sends, req)
	}
	return t.sendErr
}

func (t *fakeTwitchTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.closed = true
		close(t.events)
	}
	return nil
}

func (t *fakeTwitchTransport) emit(event twitch.Event) {
	t.events <- event
}

func (t *fakeTwitchTransport) connectCalled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connected
}

func (t *fakeTwitchTransport) closedCalled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

func (t *fakeTwitchTransport) sendsSent() []SendRequest {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]SendRequest, len(t.sends))
	copy(out, t.sends)
	return out
}

func (t *fakeTwitchTransport) repliesSent() []SendRequest {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]SendRequest, len(t.replies))
	copy(out, t.replies)
	return out
}

type blockingConnectTransport struct {
	connectEntered chan struct{}
	closedCh       chan struct{}
	closeOnce      sync.Once

	mu     sync.Mutex
	closed bool
}

func newBlockingConnectTransport() *blockingConnectTransport {
	return &blockingConnectTransport{
		connectEntered: make(chan struct{}),
		closedCh:       make(chan struct{}),
	}
}

func (t *blockingConnectTransport) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	close(t.connectEntered)
	select {
	case <-t.closedCh:
		return nil, ErrLiveChatClientClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *blockingConnectTransport) Send(context.Context, twitch.OutboundMessage) error {
	return nil
}

func (t *blockingConnectTransport) Close() error {
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		close(t.closedCh)
	})
	return nil
}

func (t *blockingConnectTransport) closedCalled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

type fakeRestartTransportFactory struct {
	mu                          sync.Mutex
	results                     []fakeFactoryResult
	created                     []*fakeTwitchTransport
	callsValue                  int
	createdBeforePreviousClosed bool
	blockedCalls                map[int]fakeFactoryBlock
}

type fakeFactoryResult struct {
	transport *fakeTwitchTransport
	err       error
}

type fakeFactoryBlock struct {
	entered chan<- struct{}
	release <-chan struct{}
}

func (f *fakeRestartTransportFactory) queueTransport(transport *fakeTwitchTransport) *fakeTwitchTransport {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, fakeFactoryResult{transport: transport})
	return transport
}

func (f *fakeRestartTransportFactory) queueError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, fakeFactoryResult{err: err})
}

func (f *fakeRestartTransportFactory) blockCall(call int, entered chan<- struct{}, release <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.blockedCalls == nil {
		f.blockedCalls = make(map[int]fakeFactoryBlock)
	}
	f.blockedCalls[call] = fakeFactoryBlock{entered: entered, release: release}
}

func (f *fakeRestartTransportFactory) newTransport(ctx context.Context) (twitch.ChatClient, error) {
	f.mu.Lock()
	f.callsValue++
	call := f.callsValue
	block := f.blockedCalls[call]
	f.mu.Unlock()

	if block.entered != nil {
		close(block.entered)
	}
	if block.release != nil {
		select {
		case <-block.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.created) > 0 {
		previous := f.created[len(f.created)-1]
		if previous != nil && !previous.closedCalled() {
			f.createdBeforePreviousClosed = true
		}
	}
	if len(f.results) == 0 {
		return nil, errors.New("missing queued transport")
	}
	result := f.results[0]
	f.results = f.results[1:]
	if result.err != nil {
		return nil, result.err
	}
	transport := result.transport
	if transport == nil {
		return nil, errors.New("missing queued transport")
	}
	f.created = append(f.created, transport)
	return transport, nil
}

func (f *fakeRestartTransportFactory) createdBeforePreviousClose() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.createdBeforePreviousClosed
}

func (f *fakeRestartTransportFactory) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.callsValue
}
