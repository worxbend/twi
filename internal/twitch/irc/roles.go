package irc

import (
	"slices"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// observeOwnRole accepts only Twitch's authenticated USERSTATE callback. A
// PRIVMSG author's badges never grant the sender privileges. Empty badges revoke
// prior privilege; departed channels and replacement sessions retain no role.
func (c *Client) observeOwnRole(message gempir.UserStateMessage) {
	c.observeOwnRoleFrom(nil, message)
}
func (c *Client) observeOwnRoleFrom(expected chatSession, message gempir.UserStateMessage) {
	channel := twitch.ChannelKey(message.Channel)
	role := sendquota.RoleNormal
	for badge, version := range message.User.Badges {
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if expected != nil && c.client != expected {
		return
	}
	if !slices.Contains(c.channels, channel) {
		return
	}
	if c.roles == nil {
		c.roles = make(map[string]sendquota.Role)
	}
	c.roles[channel] = role
}
func (c *Client) resetRoles() { c.mu.Lock(); clear(c.roles); c.mu.Unlock() }
func (c *Client) roleForChannel(channel string) sendquota.Role {
	c.mu.RLock()
	defer c.mu.RUnlock()
	role := c.roles[twitch.ChannelKey(channel)]
	if role == "" {
		return sendquota.RoleNormal
	}
	return role
}
