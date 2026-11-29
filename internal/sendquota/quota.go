// Package sendquota coordinates conservative Twitch permits across local processes.
package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

var ErrLimited = errors.New("local Twitch send quota exhausted")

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
	// FailFast returns ErrLimited at once.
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

// AcquireForRole forwards to Default().AcquireForRole for callers not yet
// given a Store.
func AcquireForRole(ctx context.Context, account, channel string, role Role, fail bool, interval time.Duration) error {
	return Default().AcquireForRole(ctx, Permit{Account: account, Channel: channel, Role: role, Policy: FailFastIf(fail), Interval: interval})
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
		wait, err := reserveRoleAt(path, permit.Channel, permit.Role, permit.Interval, s.clock())
		release()
		if err != nil {
			return err
		}
		if wait <= 0 {
			return nil
		}
		if permit.Policy == FailFast {
			return ErrLimited
		}
		if err := sleepCtx(ctx, wait); err != nil {
			return err
		}
	}
}

func reserveRoleAt(path, channel string, role Role, interval time.Duration, now time.Time) (time.Duration, error) {
	if !role.valid() {
		return 0, errors.New("invalid Twitch send role")
	}
	if interval < 0 {
		return 0, errors.New("send interval must not be negative")
	}
	effectiveInterval := interval
	if !role.Privileged() && effectiveInterval < time.Second {
		effectiveInterval = time.Second
	}
	var data journal
	if err := quotaJournal.read(path, &data); err != nil {
		return 0, err
	}
	retained := data.Permits[:0]
	var wait time.Duration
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
			if effectiveInterval-age > wait {
				wait = effectiveInterval - age
			}
			until := p.ExplicitUntil
			// Legacy journals lack role/explicit interval fields: retain their recorded
			// cooldown conservatively rather than discarding an unknown user interval.
			if p.Role == "" || !role.Privileged() {
				if p.Until.After(until) {
					until = p.Until
				}
			}
			if delay := until.Sub(now); delay > wait {
				wait = delay
			}
		}
	}
	data.Permits = retained
	limit := 20
	if role.Privileged() {
		limit = 100
	}
	if len(global) >= limit {
		sort.Slice(global, func(i, j int) bool { return global[i].Before(global[j]) })
		if delay := 30*time.Second - now.Sub(global[len(global)-limit]); delay > wait {
			wait = delay
		}
	}
	if wait > 0 {
		return wait, nil
	}
	explicitUntil := time.Time{}
	if interval > 0 {
		explicitUntil = now.Add(interval)
	}
	data.Permits = append(data.Permits, permitRecord{At: now, Channel: channel, Until: now.Add(effectiveInterval), Role: role, ExplicitUntil: explicitUntil})
	bytes, err := json.Marshal(data)
	if err != nil {
		return 0, err
	}
	if len(bytes) > 65536 {
		return 0, errors.New("quota journal capacity exceeded")
	}
	return 0, writeJournal(path, bytes)
}
