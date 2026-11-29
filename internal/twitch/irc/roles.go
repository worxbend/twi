package irc

import (
	"slices"
	"sync"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// roleTracker remembers the chat role Twitch proved for this account in each
// channel. It has its own lock, so Send reading a role never waits on
// Client.mu. The zero value is ready to use.
type roleTracker struct {
	mu    sync.RWMutex
	roles map[string]sendquota.Role
}

func (t *roleTracker) observe(channel string, role sendquota.Role) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.roles == nil {
		t.roles = make(map[string]sendquota.Role)
	}
	t.roles[channel] = role
}

func (t *roleTracker) forget(channel string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.roles, channel)
}

func (t *roleTracker) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.roles)
}

func (t *roleTracker) forChannel(channel string) sendquota.Role {
	t.mu.RLock()
	defer t.mu.RUnlock()
	role := t.roles[twitch.ChannelKey(channel)]
	if role == "" {
		return sendquota.RoleNormal
	}
	return role
}

// roleFromBadges reads the highest role a set of badges grants. A badge with
// version 0 or less grants nothing.
func roleFromBadges(badges map[string]int) sendquota.Role {
	role := sendquota.RoleNormal
	for badge, version := range badges {
		if version <= 0 {
			continue
		}
		switch badge {
		case "broadcaster":
			role = sendquota.RoleBroadcaster
		case "moderator":
			if role != sendquota.RoleBroadcaster {
				role = sendquota.RoleModerator
			}
		case "vip":
			if role == sendquota.RoleNormal {
				role = sendquota.RoleVIP
			}
		}
	}
	return role
}

// observeOwnRoleFrom accepts only Twitch's authenticated USERSTATE callback. A
// PRIVMSG author's badges never grant the sender privileges. Empty badges revoke
// prior privilege; departed channels and replacement sessions retain no role.
//
// The checks and the update share one read lock on c.mu, so a Depart cannot
// land between them and leave a role behind for a channel it just left.
func (c *Client) observeOwnRoleFrom(expected chatSession, message gempir.UserStateMessage) {
	channel := twitch.ChannelKey(message.Channel)
	role := roleFromBadges(message.User.Badges)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.client != expected {
		return
	}
	if !slices.Contains(c.channels, channel) {
		return
	}
	c.roles.observe(channel, role)
}
