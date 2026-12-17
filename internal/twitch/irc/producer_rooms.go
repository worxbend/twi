package irc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// roomReadyTimeout bounds the wait for Twitch to answer a JOIN, so a lost
// ROOMSTATE fails one Send instead of every Send until the caller's deadline.
const roomReadyTimeout = 10 * time.Second

// leaseReleaseTimeout bounds releasing a forgotten room from the session
// lease, so a slow journal cannot hold up the Send that gave up the room.
const leaseReleaseTimeout = 3 * time.Second

// JoinRefusedError reports that Twitch answered the producer's JOIN with a
// NOTICE (msg_channel_suspended, msg_banned and the like) instead of
// ROOMSTATE.
type JoinRefusedError struct {
	Channel string
	Notice  string // the NOTICE msg-id, display-safe
}

func (e *JoinRefusedError) Error() string {
	return "Twitch refused to join #" + e.Channel + ": " + e.Notice
}

// producerRoom is one channel the producer has joined or is joining.
// answered closes when Twitch answers the JOIN: with ROOMSTATE, or with a
// refusing NOTICE, in which case err is set first. Both happen under
// producerSession.roomsMu.
type producerRoom struct {
	answered chan struct{}
	err      error
}

func (r *producerRoom) isAnswered() bool {
	select {
	case <-r.answered:
		return true
	default:
		return false
	}
}

// ensureRoom joins channel on s unless a JOIN for it is already in flight or
// answered, then waits for Twitch's answer.
func (p *Producer) ensureRoom(ctx context.Context, s *producerSession, channel string) error {
	room, err := p.joinRoom(ctx, s, channel)
	if err != nil {
		return err
	}
	return p.awaitRoom(ctx, s, channel, room)
}

// joinRoom returns the room for channel, writing JOIN when there is none.
//
// The room is registered before the JOIN is written, so a fast ROOMSTATE
// cannot arrive for a room the reader does not know yet. A failed write ends
// the session, which closes its lease, this room's included: after a
// timed-out write a TLS connection is unusable, and keeping the room would
// leave the next Send waiting on a JOIN that never went out.
func (p *Producer) joinRoom(ctx context.Context, s *producerSession, channel string) (*producerRoom, error) {
	s.roomsMu.Lock()
	room, joined := s.rooms[channel]
	count := len(s.rooms)
	s.roomsMu.Unlock()
	if joined {
		return room, nil
	}
	if count >= twitch.MaxJoinedChannels {
		return nil, fmt.Errorf("IRC producer channel selection exceeds %d", twitch.MaxJoinedChannels)
	}
	if err := p.leaseRoom(ctx, s, channel); err != nil {
		return nil, err
	}
	if err := p.config.ReserveJoin(ctx, p.config.Login); err != nil {
		s.releaseRoom(channel)
		return nil, err
	}
	room = &producerRoom{answered: make(chan struct{})}
	s.roomsMu.Lock()
	s.rooms[channel] = room
	s.roomsMu.Unlock()
	if err := p.write(ctx, s, "JOIN #"+channel); err != nil {
		p.shutdownSession(s)
		p.session = nil
		return nil, err
	}
	return room, nil
}

// awaitRoom waits for Twitch to answer the JOIN for room. A refused or
// unanswered JOIN forgets the room, so the next Send joins again. A caller
// that gives up first leaves the room pending: its JOIN is still in flight.
func (p *Producer) awaitRoom(ctx context.Context, s *producerSession, channel string, room *producerRoom) error {
	wait, cancel := context.WithTimeout(ctx, roomReadyTimeout)
	defer cancel()
	select {
	case <-room.answered:
	case <-s.done:
		return errors.New("IRC channel readiness failed")
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-wait.Done():
		if err := ctx.Err(); err != nil {
			return err
		}
		s.forgetRoom(channel)
		return fmt.Errorf("IRC channel #%s not ready after %s: %w", channel, roomReadyTimeout, context.DeadlineExceeded)
	}
	if room.err != nil {
		s.forgetRoom(channel)
		return room.err
	}
	return nil
}

// answerRoom settles a pending JOIN: a nil err means ROOMSTATE arrived,
// anything else means Twitch refused it. Answers for unknown or already
// answered rooms are ignored; a NOTICE after ROOMSTATE describes later
// channel state, not the JOIN.
func (s *producerSession) answerRoom(channel string, err error) {
	s.roomsMu.Lock()
	defer s.roomsMu.Unlock()
	room := s.rooms[channel]
	if room == nil || room.isAnswered() {
		return
	}
	room.err = err
	close(room.answered)
}

// forgetRoom drops channel's room and releases it from the session lease.
func (s *producerSession) forgetRoom(channel string) {
	s.roomsMu.Lock()
	_, known := s.rooms[channel]
	delete(s.rooms, channel)
	s.roomsMu.Unlock()
	if known {
		s.releaseRoom(channel)
	}
}

// leaseRoom adds channel to s's lease, opening the lease with the first room.
func (p *Producer) leaseRoom(ctx context.Context, s *producerSession, channel string) error {
	s.roomsMu.Lock()
	closed := s.closed
	lease := s.lease
	s.roomsMu.Unlock()
	if closed {
		return p.sessionClosedError()
	}
	if lease != nil {
		return lease.Add(ctx, []string{channel})
	}
	lease, err := p.config.ReserveChannels(ctx, p.config.Login, []string{channel})
	if err != nil {
		return err
	}
	if lease == nil {
		return nil
	}
	s.roomsMu.Lock()
	if s.closed {
		s.roomsMu.Unlock()
		closeLease(lease)
		return p.sessionClosedError()
	}
	s.lease = lease
	stopWatch := s.leaseStop
	s.wg.Go(func() {
		select {
		case <-lease.Errors():
			p.closeSession(s)
		case <-stopWatch:
		}
	})
	s.roomsMu.Unlock()
	return nil
}

func (p *Producer) sessionClosedError() error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	return errors.New("IRC producer session closed")
}

// releaseRoom removes channel from s's lease. A failed removal is ignored:
// the room then stays counted until the session closes its lease, which
// errs toward the account cap, never past it.
func (s *producerSession) releaseRoom(channel string) {
	s.roomsMu.Lock()
	lease := s.lease
	s.roomsMu.Unlock()
	if lease == nil {
		return
	}
	bounded, cancel := context.WithTimeout(context.Background(), leaseReleaseTimeout)
	defer cancel()
	_ = lease.Remove(bounded, channel)
}

func closeLease(lease *sendquota.ChannelLease) {
	if lease != nil {
		_ = lease.Close()
	}
}

func cancelWith(ctx, bound context.Context) (context.Context, func()) {
	opCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	stop := context.AfterFunc(bound, func() {
		defer close(done)
		cancel()
	})
	return opCtx, func() {
		if !stop() {
			<-done
		}
		cancel()
	}
}

func (p *Producer) readTimeout() time.Duration {
	if p.config.ReadTimeout <= 0 {
		return defaultProducerReadTimeout
	}
	return p.config.ReadTimeout
}

func (p *Producer) readSession(session *producerSession) {
	reader := newLineScanner(session.conn)
	timeout := p.readTimeout()
	for {
		if err := session.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
			session.signalWelcome(twitch.NewSafeError("IRC connection closed before registration", err))
			return
		}
		if !reader.Scan() {
			break
		}
		if !p.handleServerLine(session, reader.Text()) {
			return
		}
	}
	readErr := reader.Err()
	if readErr == nil {
		readErr = io.EOF
	}
	session.signalWelcome(twitch.NewSafeError("IRC connection closed before registration", readErr))
}

// signalWelcome reports the registration outcome to connect; only the first
// outcome counts.
func (s *producerSession) signalWelcome(err error) {
	select {
	case s.welcome <- err:
	default:
	}
}

func producerCommand(line string) (string, []string) {
	fields := strings.Fields(line)
	index := 0
	if index < len(fields) && strings.HasPrefix(fields[index], "@") {
		index++
	}
	if index < len(fields) && strings.HasPrefix(fields[index], ":") {
		index++
	}
	if index >= len(fields) {
		return "", nil
	}
	return fields[index], fields[index+1:]
}
