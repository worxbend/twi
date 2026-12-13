package irc

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

type sessionConfig struct {
	dial                      func(context.Context) (net.Conn, error)
	reserve                   func(context.Context, sendquota.ConnectionKind, int) error
	pingInterval, readTimeout time.Duration
	// onConnect runs once, on the first 001. onMessage receives every parsed
	// message except PING, PONG and 001, which the session answers itself.
	// Both are fixed at construction and run on the read loop.
	onConnect func()
	onMessage func(gempir.Message)
}

type sessionQueues struct {
	outgoing chan string
	controls chan string
	joins    chan string
}

// managedSession uses the maintained upstream parser while giving twi sole
// ownership of socket lifetime. A failed session never opens a hidden replacement.
type managedSession struct {
	sessionConfig
	sessionQueues
	Capabilities        []string
	username, token     string
	writeMu             sync.Mutex
	mu                  sync.Mutex
	channels            []string
	registered, started bool
	conn                net.Conn
	cancel              context.CancelFunc
	terminal            error
	closed              bool
}

var _ chatSession = (*managedSession)(nil)

// newManagedSession builds a session that reports to onConnect and onMessage.
// A nil callback ignores what it would have received.
func newManagedSession(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) *managedSession {
	if onConnect == nil {
		onConnect = func() {}
	}
	if onMessage == nil {
		onMessage = func(gempir.Message) {}
	}
	return &managedSession{
		sessionConfig: sessionConfig{
			dial:         dialTwitchIRC,
			reserve:      connectionPermits(sendquota.Default(), username),
			pingInterval: 30 * time.Second,
			readTimeout:  90 * time.Second,
			onConnect:    onConnect,
			onMessage:    onMessage,
		},
		sessionQueues: sessionQueues{
			outgoing: make(chan string, 128),
			controls: make(chan string, 16),
			joins:    make(chan string, twitch.MaxJoinedChannels),
		},
		Capabilities: []string{
			gempir.TagsCapability,
			gempir.CommandsCapability,
			gempir.MembershipCapability,
		},
		username: username,
		token:    token,
		channels: normalizeChannels(channels),
	}
}

// connectionPermits takes username's IRC connection permits from quota.
func connectionPermits(quota *sendquota.Store, username string) func(context.Context, sendquota.ConnectionKind, int) error {
	account := strings.ToLower(username)
	return func(ctx context.Context, kind sendquota.ConnectionKind, count int) error {
		return quota.AcquireConnection(ctx, account, kind, count)
	}
}

func (s *managedSession) ConnectContext(parent context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("IRC session Connect called more than once")
	}
	if s.closed {
		s.mu.Unlock()
		return gempir.ErrClientDisconnected
	}
	s.started = true
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.mu.Unlock()
	defer cancel()
	if err := s.reserve(ctx, sendquota.ConnectionAuth, 1); err != nil {
		return err
	}
	conn, err := s.dial(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = conn.Close()
		return gempir.ErrClientDisconnected
	}
	s.conn = conn
	s.mu.Unlock()
	defer conn.Close()
	// Cancellation closes the socket, including a blocked read or write.
	stopped := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stopped:
		}
	}()
	defer func() { close(stopped); <-watchDone }()
	for _, line := range registrationLines(s.Capabilities, s.token, s.username) {
		if err = s.write(conn, line); err != nil {
			return s.result(ctx, err)
		}
	}
	var workers sync.WaitGroup
	workers.Go(func() { s.writer(ctx, conn) })
	workers.Go(func() { s.joiner(ctx) })
	workers.Go(func() { s.pinger(ctx) })
	defer func() { endRegistration(s); cancel(); _ = conn.Close(); workers.Wait() }()
	return s.readLoop(ctx, conn)
}

func (s *managedSession) readLoop(ctx context.Context, conn net.Conn) error {
	scanner := newLineScanner(conn)
	for {
		if err := conn.SetReadDeadline(time.Now().Add(s.readTimeout)); err != nil {
			return s.result(ctx, err)
		}
		if !scanner.Scan() {
			err := scanner.Err()
			if err == nil {
				err = io.EOF
			}
			return s.result(ctx, err)
		}
		parsed := gempir.ParseMessage(scanner.Text())
		if s.answerWire(ctx, parsed) {
			continue
		}
		s.onMessage(parsed)
		if err := sessionEnd(parsed); err != nil {
			return err
		}
	}
}

// answerWire handles the messages that belong to the connection rather than
// to chat: it answers PING, ignores PONG and registers on 001. It reports
// whether it consumed the message, so the caller does not forward it.
func (s *managedSession) answerWire(ctx context.Context, parsed gempir.Message) bool {
	switch message := parsed.(type) {
	case *gempir.PingMessage:
		s.enqueue(ctx, s.controls, "PONG :"+message.Message)
		return true
	case *gempir.PongMessage:
		return true
	case *gempir.RawMessage:
		if message.RawType != "001" {
			return false
		}
		s.mu.Lock()
		first := !s.registered
		s.registered = true
		channels := append([]string(nil), s.channels...)
		s.mu.Unlock()
		if first {
			s.onConnect()
			for _, channel := range channels {
				s.enqueue(ctx, s.joins, channel)
			}
		}
		return true
	}
	return false
}

// sessionEnd is the error that ends the session after a forwarded message: a
// login rejection or Twitch's RECONNECT. Any other message returns nil.
func sessionEnd(parsed gempir.Message) error {
	switch message := parsed.(type) {
	case *gempir.NoticeMessage:
		if isAuthNoticeText(message.Message) {
			return gempir.ErrLoginAuthenticationFailed
		}
	case *gempir.ReconnectMessage:
		return errors.New("twitch requested IRC reconnect")
	}
	return nil
}
func (s *managedSession) result(ctx context.Context, fallback error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal != nil {
		return s.terminal
	}
	if s.closed {
		return gempir.ErrClientDisconnected
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fallback
}
func (s *managedSession) fail(err error) {
	s.mu.Lock()
	if s.terminal == nil {
		s.terminal = err
	}
	cancel := s.cancel
	conn := s.conn
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}
func (s *managedSession) Disconnect() error {
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	conn := s.conn
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		return conn.Close()
	}
	return nil
}
func (s *managedSession) write(conn net.Conn, line string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.writeUnlocked(conn, line)
}
func (s *managedSession) writeUnlocked(conn net.Conn, line string) error {
	if err := conn.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	return writeLine(conn, line)
}
func (s *managedSession) enqueue(ctx context.Context, queue chan string, line string) {
	select {
	case queue <- line:
	case <-ctx.Done():
	default:
		s.fail(errors.New("IRC outbound queue full; session closed"))
	}
}
func (s *managedSession) writer(ctx context.Context, conn net.Conn) {
	for {
		var line string
		// Keepalives precede buffered chat and channel commands.
		select {
		case <-ctx.Done():
			return
		case line = <-s.controls:
		default:
		}
		if line == "" {
			select {
			case <-ctx.Done():
				return
			case line = <-s.controls:
			case line = <-s.outgoing:
			}
		}
		if err := s.write(conn, line); err != nil {
			s.fail(err)
			return
		}
	}
}
func (s *managedSession) joiner(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case channel := <-s.joins:
			if err := s.reserve(ctx, sendquota.ConnectionJoins, 1); err != nil {
				if ctx.Err() == nil {
					s.fail(err)
				}
				return
			}
			s.writeMu.Lock()
			s.mu.Lock()
			wanted := slices.Contains(s.channels, channel)
			conn := s.conn
			s.mu.Unlock()
			var err error
			if wanted && conn != nil {
				err = s.writeUnlocked(conn, "JOIN #"+channel)
			}
			s.writeMu.Unlock()
			if err != nil {
				s.fail(err)
				return
			}
		}
	}
}
func (s *managedSession) pinger(ctx context.Context) {
	ticker := time.NewTicker(s.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.enqueue(ctx, s.controls, "PING :twi")
		}
	}
}
func (s *managedSession) Join(channels ...string) {
	s.mu.Lock()
	var added []string
	for _, channel := range normalizeChannels(channels) {
		if !slices.Contains(s.channels, channel) {
			if len(s.channels) >= twitch.MaxJoinedChannels {
				s.mu.Unlock()
				s.fail(errors.New("IRC channel limit exceeded"))
				return
			}
			s.channels = append(s.channels, channel)
			added = append(added, channel)
		}
	}
	active := s.registered
	ctx := context.Background()
	s.mu.Unlock()
	if active {
		for _, channel := range added {
			s.enqueue(ctx, s.joins, channel)
		}
	}
}

// Part keeps the channel when its PART does not fit the queue: the server
// still has it joined, and the caller gets the error to retry.
func (s *managedSession) Part(channel string) error {
	channel = normalizeChannel(channel)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.registered {
		if err := offer(s.outgoing, "PART #"+channel); err != nil {
			return err
		}
	}
	s.channels = slices.DeleteFunc(s.channels, func(current string) bool { return current == channel })
	return nil
}
func (s *managedSession) Say(channel, text string) error {
	return offerRegistered(s, "PRIVMSG #"+channel+" :"+truncateChatMessage(text))
}
func (s *managedSession) Reply(channel, parent, text string) error {
	if parent == "" {
		return errors.New("IRC reply needs a parent message identifier")
	}
	if err := validateReplyParentID(parent); err != nil {
		return err
	}
	return offerRegistered(s, "@reply-parent-msg-id="+parent+" PRIVMSG #"+channel+" :"+truncateChatMessage(text))
}
