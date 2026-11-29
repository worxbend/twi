package irc

import (
	"context"
	"sync"

	gempir "github.com/gempir/go-twitch-irc/v4"
)

type fakeIRCSession struct {
	username string
	token    string
	channels []string

	mu          sync.Mutex
	connectErr  error
	connects    int
	disconnects int
	onConnect   func()
	onMessage   func(gempir.Message)
	// holdConnection, when set, makes Connect block until Disconnect is
	// called, which is what the real session does: it returns only when the
	// connection ends. A fake that returns immediately makes the client tear
	// the event channel down while the test is still delivering into it.
	holdConnection chan struct{}
	// onConnectGate, when set, is waited on inside Connect before the
	// registered OnConnect callback fires, letting a test land a Close in
	// the dial window the registration guard covers.
	onConnectGate chan struct{}
	says          []string
	replies       []string
	joined        []string
	departed      []string
}

var _ chatSession = (*fakeIRCSession)(nil)

// fixedSession is a Config.sessionFactory that hands out one prebuilt session.
func fixedSession(session *fakeIRCSession) sessionFactory {
	return func(_, _ string, _ []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		session.bind(onConnect, onMessage)
		return session
	}
}

// newFakeSession is the fake twin of newManagedSession, with the sessionFactory
// signature.
func newFakeSession(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) *fakeIRCSession {
	return &fakeIRCSession{username: username, token: token, channels: append([]string(nil), channels...), onConnect: onConnect, onMessage: onMessage}
}

// bind installs the callbacks the factory was given, as the real session's
// constructor does.
func (s *fakeIRCSession) bind(onConnect func(), onMessage func(gempir.Message)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onConnect, s.onMessage = onConnect, onMessage
}

func (s *fakeIRCSession) Join(channels ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.joined = append(s.joined, channels...)
}

func (s *fakeIRCSession) Part(channel string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.departed = append(s.departed, channel)
	return nil
}

func (s *fakeIRCSession) ConnectContext(context.Context) error {
	s.mu.Lock()
	s.connects++
	err := s.connectErr
	onConnect := s.onConnect
	hold := s.holdConnection
	gate := s.onConnectGate
	s.mu.Unlock()
	if err == nil && onConnect != nil {
		if gate != nil {
			<-gate
		}
		onConnect()
	}
	if err == nil && hold != nil {
		<-hold
	}
	return err
}

// holdOpen makes this session behave like a live one: Connect blocks until
// Disconnect, so the client keeps its event channel open in between.
func (s *fakeIRCSession) holdOpen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdConnection = make(chan struct{})
}

func (s *fakeIRCSession) Disconnect() error {
	s.mu.Lock()
	s.disconnects++
	hold := s.holdConnection
	s.holdConnection = nil
	s.mu.Unlock()
	if hold != nil {
		close(hold)
	}
	return nil
}

func (s *fakeIRCSession) Say(channel, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.says = append(s.says, channel+"\x00"+text)
	return nil
}

func (s *fakeIRCSession) Reply(channel, parentMsgID, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, channel+"\x00"+parentMsgID+"\x00"+text)
	return nil
}

// deliverPrivateMessage drives the handler the client registered, standing in
// for the library delivering a line off the socket.
func (s *fakeIRCSession) deliverPrivateMessage(message gempir.PrivateMessage) {
	s.mu.Lock()
	callback := s.onMessage
	s.mu.Unlock()
	if callback != nil {
		callback(&message)
	}
}

// deliver drives the message handler the client registered with any parsed
// message, as the real session does for each line it reads.
func (s *fakeIRCSession) deliver(message gempir.Message) {
	s.mu.Lock()
	callback := s.onMessage
	s.mu.Unlock()
	if callback != nil {
		callback(message)
	}
}

// joinedChannels is every channel Join queued on this session.
func (s *fakeIRCSession) joinedChannels() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.joined...)
}

func (s *fakeIRCSession) connectCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connects
}

func (s *fakeIRCSession) saidLines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.says...)
}

func (s *fakeIRCSession) disconnectCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disconnects
}
