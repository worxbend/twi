package irc

import (
	"sync"

	gempir "github.com/gempir/go-twitch-irc/v4"
)

type fakeIRCSession struct {
	username string
	token    string
	channels []string

	mu               sync.Mutex
	connectErr       error
	connects         int
	disconnects      int
	onConnect        func()
	onPrivateMessage func(gempir.PrivateMessage)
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
func fixedSession(session chatSession) sessionFactory {
	return func(string, string, []string) chatSession { return session }
}

func (s *fakeIRCSession) Join(channels ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.joined = append(s.joined, channels...)
}

func (s *fakeIRCSession) Depart(channel string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.departed = append(s.departed, channel)
	return nil
}

func (s *fakeIRCSession) Connect() error {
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

func (s *fakeIRCSession) OnConnect(callback func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onConnect = callback
}

func (s *fakeIRCSession) OnPrivateMessage(callback func(gempir.PrivateMessage)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onPrivateMessage = callback
}

// deliverPrivateMessage drives the handler the client registered, standing in
// for the library delivering a line off the socket.
func (s *fakeIRCSession) deliverPrivateMessage(message gempir.PrivateMessage) {
	s.mu.Lock()
	callback := s.onPrivateMessage
	s.mu.Unlock()
	if callback != nil {
		callback(message)
	}
}
func (s *fakeIRCSession) OnNoticeMessage(func(gempir.NoticeMessage))         {}
func (s *fakeIRCSession) OnUserNoticeMessage(func(gempir.UserNoticeMessage)) {}
func (s *fakeIRCSession) OnRoomStateMessage(func(gempir.RoomStateMessage))   {}
func (s *fakeIRCSession) OnClearChatMessage(func(gempir.ClearChatMessage))   {}
func (s *fakeIRCSession) OnClearMessage(func(gempir.ClearMessage))           {}
func (s *fakeIRCSession) OnUserStateMessage(func(gempir.UserStateMessage))   {}
func (s *fakeIRCSession) OnUserJoinMessage(func(gempir.UserJoinMessage))     {}
func (s *fakeIRCSession) OnUserPartMessage(func(gempir.UserPartMessage))     {}
func (s *fakeIRCSession) OnReconnectMessage(func(gempir.ReconnectMessage))   {}
func (s *fakeIRCSession) OnUnsetMessage(func(gempir.RawMessage))             {}

func (s *fakeIRCSession) connectCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connects
}
