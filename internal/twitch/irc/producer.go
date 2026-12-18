package irc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// Producer writes PRIVMSG synchronously. A completed TCP/TLS write is unconfirmed,
// not a Twitch acceptance receipt. It never uses the UI adapter's enqueue queue.
type Producer struct {
	mu      sync.Mutex
	writeMu sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	config  ProducerConfig
	session *producerSession
}

const defaultProducerReadTimeout = 6 * time.Minute

type ProducerConfig struct {
	Login string
	Token func() string
	Dial  func(context.Context) (net.Conn, error)
	// ReadTimeout bounds how long the reader waits for a line from Twitch before
	// closing a silent/half-open connection. Non-positive defaults to 6 minutes.
	ReadTimeout time.Duration
	// Quota backs the nil reservation funcs below. Nil means
	// sendquota.Default().
	Quota       *sendquota.Store
	ReserveJoin func(context.Context, string) error
	ReserveAuth func(context.Context, string) error
	// ReserveChannels opens a session's one channel lease with its first
	// room; later rooms grow it with Add.
	ReserveChannels func(ctx context.Context, login string, channels []string) (*sendquota.ChannelLease, error)
}
type producerSession struct {
	conn    net.Conn
	token   string
	done    chan struct{}
	welcome chan error
	roomsMu sync.Mutex
	closed  bool
	rooms   map[string]*producerRoom
	// lease holds every room of the session, under roomsMu. It is opened
	// with the first room and closed with the session.
	lease     *sendquota.ChannelLease
	leaseStop chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

func NewProducer(ctx context.Context, config ProducerConfig) (*Producer, error) {
	channel, err := twitch.ParseChannel(config.Login)
	if err != nil || config.Token == nil {
		return nil, errors.New("IRC producer requires validated login and token source")
	}
	config.Login = channel.String()
	if config.Dial == nil {
		config.Dial = dialTwitchIRC
	}
	if config.ReadTimeout <= 0 {
		config.ReadTimeout = defaultProducerReadTimeout
	}
	quota := config.Quota
	if quota == nil {
		quota = sendquota.Default()
	}
	if config.ReserveAuth == nil {
		config.ReserveAuth = func(ctx context.Context, login string) error {
			return quota.AcquireConnection(ctx, login, sendquota.ConnectionAuth, 1)
		}
	}
	if config.ReserveJoin == nil {
		config.ReserveJoin = func(ctx context.Context, login string) error {
			return quota.AcquireConnection(ctx, login, sendquota.ConnectionJoins, 1)
		}
	}
	if config.ReserveChannels == nil {
		config.ReserveChannels = quota.ReserveChannels
	}
	lifetime, cancel := context.WithCancel(ctx)
	return &Producer{ctx: lifetime, cancel: cancel, config: config}, nil
}
func (p *Producer) Close() error {
	p.cancel()
	p.mu.Lock()
	session := p.session
	p.session = nil
	p.mu.Unlock()
	p.shutdownSession(session)
	return nil
}

func (p *Producer) closeSession(s *producerSession) {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.roomsMu.Lock()
		s.closed = true
		lease := s.lease
		s.lease = nil
		if s.leaseStop != nil {
			close(s.leaseStop)
		}
		s.roomsMu.Unlock()
		_ = s.conn.Close()
		closeLease(lease)
	})
}

func (p *Producer) shutdownSession(s *producerSession) {
	if s == nil {
		return
	}
	p.closeSession(s)
	<-s.done
}

func (p *Producer) Send(ctx context.Context, message twitch.OutboundMessage) error {
	if err := validateProducerWire(message); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	opCtx, finishOp := cancelWith(ctx, p.ctx)
	defer finishOp()
	channel, err := twitch.ParseChannel(message.Channel)
	if err != nil {
		return err
	}
	if p.session != nil {
		select {
		case <-p.session.done:
			p.shutdownSession(p.session)
			p.session = nil
		default:
		}
	}
	token, err := validateProducerToken(p.config.Token())
	if err != nil {
		return err
	}
	if p.session == nil || p.session.token != token {
		p.shutdownSession(p.session)
		p.session = nil
		if err := p.connect(opCtx, token); err != nil {
			return err
		}
	}
	session := p.session
	select {
	case <-session.done:
		p.shutdownSession(session)
		p.session = nil
		return errors.New("IRC producer connection ended before write")
	default:
	}
	if err := p.ensureRoom(opCtx, session, channel.String()); err != nil {
		return err
	}
	command := producerPrivmsgCommand(channel.String(), message)
	err = p.write(opCtx, session, command)
	if err != nil {
		p.shutdownSession(session)
		p.session = nil
	}
	return err
}

func producerPrivmsgCommand(channel string, message twitch.OutboundMessage) string {
	text := message.Text
	if message.Action {
		text = actionWireTextPreservingSpaces(text)
	}
	command := "PRIVMSG #" + channel + " :" + text
	if message.ReplyToMessageID != "" {
		command = "@reply-parent-msg-id=" + message.ReplyToMessageID + " " + command
	}
	return command
}

func validateProducerToken(raw string) (string, error) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("IRC OAuth token contains forbidden control: %w", twitch.ErrAuthFailed)
		}
	}
	token := twitch.NormalizeIRCOAuthToken(raw)
	if token == "" {
		return "", twitch.ErrAuthFailed
	}
	body := token
	if strings.HasPrefix(strings.ToLower(token), "oauth:") {
		body = token[len("oauth:"):]
	}
	if body == "" {
		return "", twitch.ErrAuthFailed
	}
	if hasWireSeparator(body) {
		return "", fmt.Errorf("IRC OAuth token contains forbidden separator: %w", twitch.ErrAuthFailed)
	}
	return token, nil
}
func actionWireTextPreservingSpaces(text string) string { return "\x01ACTION " + text + "\x01" }
func (p *Producer) write(ctx context.Context, s *producerSession, line string) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(writeTimeout)
	if value, ok := ctx.Deadline(); ok && value.Before(deadline) {
		deadline = value
	}
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return twitch.NewSafeError("IRC write outcome unknown", err)
	}
	finished := make(chan struct{})
	stopped := context.AfterFunc(ctx, func() { _ = s.conn.SetWriteDeadline(time.Now()); close(finished) })
	defer func() {
		if !stopped() {
			<-finished
		}
	}()
	if err := writeLine(s.conn, line); err != nil {
		return twitch.NewSafeError("IRC write outcome unknown", err)
	}
	return nil
}
func (p *Producer) connect(ctx context.Context, token string) error {
	if err := p.config.ReserveAuth(ctx, p.config.Login); err != nil {
		return err
	}
	conn, err := p.config.Dial(ctx)
	if err != nil {
		return twitch.NewSafeError("IRC producer connection failed", err)
	}
	session := &producerSession{
		conn:      conn,
		token:     token,
		done:      make(chan struct{}),
		welcome:   make(chan error, 1),
		rooms:     map[string]*producerRoom{},
		leaseStop: make(chan struct{}),
	}
	afterDone := make(chan struct{})
	stop := context.AfterFunc(p.ctx, func() {
		defer close(afterDone)
		p.closeSession(session)
	})
	go func() {
		defer close(session.done)
		defer session.wg.Wait()
		defer func() {
			if !stop() {
				<-afterDone
			}
		}()
		defer p.closeSession(session)
		p.readSession(session)
	}()
	for _, line := range registrationLines([]string{gempir.TagsCapability, gempir.CommandsCapability}, token, p.config.Login) {
		if err := p.write(ctx, session, line); err != nil {
			p.shutdownSession(session)
			return err
		}
	}
	if err := p.awaitWelcome(ctx, session); err != nil {
		p.shutdownSession(session)
		return err
	}
	p.session = session
	return nil
}

func (p *Producer) awaitWelcome(ctx context.Context, session *producerSession) error {
	select {
	case err := <-session.welcome:
		return err
	case <-session.done:
		select {
		case err := <-session.welcome:
			if err != nil {
				return err
			}
		default:
		}
		return twitch.NewSafeError("IRC connection closed before registration", io.EOF)
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
}

// handleServerLine acts on one line from Twitch and reports whether to keep
// reading. A line the parser rejects is skipped, as an unknown command is.
func (p *Producer) handleServerLine(s *producerSession, line string) bool {
	parsed, err := parseWireLine(line)
	if err != nil {
		return true
	}
	switch message := parsed.(type) {
	case *gempir.PingMessage:
		bounded, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		err := p.write(bounded, s, "PONG :"+stripControlChars(message.Message))
		cancel()
		return err == nil
	case *gempir.ReconnectMessage:
		return false
	case *gempir.RawMessage:
		if message.RawType == "001" {
			s.signalWelcome(nil)
		}
	case *gempir.NoticeMessage:
		return s.handleNotice(message)
	case *gempir.RoomStateMessage:
		s.answerRoom(twitch.ChannelKey(message.Channel), nil)
	}
	return true
}

// handleNotice reports whether to keep reading. A login-failure notice fails
// registration and ends the session. Any other tagged notice for a room
// still waiting on ROOMSTATE is Twitch refusing that JOIN.
func (s *producerSession) handleNotice(notice *gempir.NoticeMessage) bool {
	if isAuthNoticeText(notice.Message) {
		s.signalWelcome(twitch.ErrAuthFailed)
		return false
	}
	if notice.MsgID != "" {
		channel := twitch.ChannelKey(notice.Channel)
		s.answerRoom(channel, &JoinRefusedError{Channel: channel, Notice: textsafe.Display(notice.MsgID)})
	}
	return true
}

func validateProducerWire(message twitch.OutboundMessage) error {
	if !utf8.ValidString(message.Text) || strings.TrimSpace(message.Text) == "" {
		return errors.New("IRC message requires nonempty valid UTF-8")
	}
	limit := twitch.MaxChatMessageRunes
	if message.Action {
		limit -= 9
	}
	if utf8.RuneCountInString(message.Text) > limit {
		return errors.New("IRC message exceeds framed character limit")
	}
	for _, character := range message.Text {
		if unicode.IsControl(character) {
			return errors.New("IRC message contains forbidden control")
		}
	}
	return validateReplyParentID(message.ReplyToMessageID)
}
