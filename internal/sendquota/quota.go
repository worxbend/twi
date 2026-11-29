// Package sendquota coordinates conservative Twitch permits across local processes.
package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// Role is a destination-specific privilege proven by Twitch identity or own
// USERSTATE. Callers must never derive it from a message author or user flag.
type Role string

const (
	RoleNormal      Role = "normal"
	RoleBroadcaster Role = "broadcaster"
	RoleModerator   Role = "moderator"
	RoleVIP         Role = "vip"
)

func (r Role) Privileged() bool { return r == RoleBroadcaster || r == RoleModerator || r == RoleVIP }
func (r Role) valid() bool      { return r == RoleNormal || r.Privileged() }

type permitRecord struct {
	Role          Role      `json:"role,omitempty"`
	ExplicitUntil time.Time `json:"explicit_until,omitempty"`
	At            time.Time `json:"at"`
	Channel       string    `json:"channel"`
	Until         time.Time `json:"until"`
}
type journal struct {
	Permits []permitRecord `json:"permits"`
}

var quotaJournal = journalFile{
	limit:     65536,
	insecure:  "quota journal must be private regular file",
	oversized: "quota journal oversized",
	invalid:   "invalid quota journal",
}

// WaitPolicy says what a send permit request does while the quota is spent.
// The zero value waits.
type WaitPolicy int

const (
	// Wait blocks until the permit frees up or the context ends.
	Wait WaitPolicy = iota
	// FailFast returns a *LimitError, which matches ErrLimited, at once.
	FailFast
)

// Permit is one request to send to a channel.
type Permit struct {
	Account string
	Channel string
	Role    Role
	Policy  WaitPolicy
	// Interval is the caller's minimum gap between sends to Channel. It is
	// retained across processes and never relaxed.
	Interval time.Duration
}

// FailFastIf returns Wait, or FailFast when fail is true. It adapts a
// command-line "fail rather than wait" flag.
func FailFastIf(fail bool) WaitPolicy {
	if fail {
		return FailFast
	}
	return Wait
}

// AcquireForRole reserves before sending; a crash consumes the permit until
// its window expires. It applies both shared account buckets. Every
// reservation counts against the normal 20/30s bucket; proven privileged
// destinations may continue up to 100/30s and are exempt from the platform's
// per-channel one-second pace. Explicit caller intervals are retained across
// processes and never relaxed.
func (s *Store) AcquireForRole(ctx context.Context, permit Permit) error {
	dir, err := s.dir(sendPermitNamespace)
	if err != nil {
		return err
	}
	if !permit.Role.valid() {
		return errors.New("invalid Twitch send role")
	}
	if permit.Interval < 0 {
		return errors.New("send interval must not be negative")
	}
	if err := ensureStateDir(dir, "quota directory must be private and not a symlink"); err != nil {
		return err
	}
	path := accountJournalPath(dir, permit.Account)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		release, err := lock(ctx, path+".lock")
		if err != nil {
			return err
		}
		limit, err := reserveRoleAt(path, permit.Channel, permit.Role, permit.Interval, s.clock())
		release()
		if err != nil {
			return err
		}
		if limit == nil {
			return nil
		}
		if permit.Policy == FailFast {
			return limit
		}
		if err := sleepCtx(ctx, limit.RetryAfter); err != nil {
			return err
		}
	}
}

// reserveRoleAt records a permit for channel in the journal at path, or
// returns the limit that refuses it. A nil *LimitError and nil error mean
// the permit was recorded.
func reserveRoleAt(path, channel string, role Role, interval time.Duration, now time.Time) (*LimitError, error) {
	if !role.valid() {
		return nil, errors.New("invalid Twitch send role")
	}
	if interval < 0 {
		return nil, errors.New("send interval must not be negative")
	}
	effectiveInterval := interval
	if !role.Privileged() && effectiveInterval < time.Second {
		effectiveInterval = time.Second
	}
	var data journal
	if err := quotaJournal.read(path, &data); err != nil {
		return nil, err
	}
	retained := data.Permits[:0]
	var pace time.Duration
	global := make([]time.Time, 0, 100)
	for _, p := range data.Permits {
		age := now.Sub(p.At)
		if age < 30*time.Second {
			global = append(global, p.At)
		}
		if age < 30*time.Second || p.Until.After(now) {
			retained = append(retained, p)
		}
		if p.Channel == channel {
			pace = max(pace, p.channelDelay(role, effectiveInterval, now))
		}
	}
	data.Permits = retained
	// The window binds only when it outlasts the pace.
	if window := accountWindowDelay(global, role, now); window > pace {
		return &LimitError{Reason: AccountWindow, RetryAfter: window}, nil
	}
	if pace > 0 {
		return &LimitError{Reason: ChannelPace, RetryAfter: pace}, nil
	}
	explicitUntil := time.Time{}
	if interval > 0 {
		explicitUntil = now.Add(interval)
	}
	data.Permits = append(data.Permits, permitRecord{At: now, Channel: channel, Until: now.Add(effectiveInterval), Role: role, ExplicitUntil: explicitUntil})
	return nil, data.write(path)
}

// channelDelay is how long p, an earlier permit for the same channel, holds
// off a new one with role and effectiveInterval.
func (p permitRecord) channelDelay(role Role, effectiveInterval time.Duration, now time.Time) time.Duration {
	wait := effectiveInterval - now.Sub(p.At)
	until := p.ExplicitUntil
	// Legacy journals lack role/explicit interval fields: retain their recorded
	// cooldown conservatively rather than discarding an unknown user interval.
	if p.Role == "" || !role.Privileged() {
		if p.Until.After(until) {
			until = p.Until
		}
	}
	return max(wait, until.Sub(now))
}

// accountWindowDelay is how long the account's permits from the last 30
// seconds, recent, hold off a new one with role: 20 count against a normal
// sender, 100 against a privileged one.
func accountWindowDelay(recent []time.Time, role Role, now time.Time) time.Duration {
	limit := 20
	if role.Privileged() {
		limit = 100
	}
	if len(recent) < limit {
		return 0
	}
	sort.Slice(recent, func(i, j int) bool { return recent[i].Before(recent[j]) })
	return 30*time.Second - now.Sub(recent[len(recent)-limit])
}

// write replaces the journal at path with data.
func (data journal) write(path string) error {
	bytes, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if len(bytes) > 65536 {
		return errors.New("quota journal capacity exceeded")
	}
	return writeJournal(path, bytes)
}
