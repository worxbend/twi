package twitch

import (
	"math/bits"
	"strings"
)

// Role is the set of chat roles a user holds in one channel, as Twitch
// signals them through badges. The zero value holds no role.
//
// The flags are ordered by precedence: a higher bit outranks every lower
// one, which is Twitch's own badge ordering. The roster, the role filter
// and the mention strip each mapped badge sets to roles themselves and had
// started to disagree about names ("mod" against "moderator"); the mapping
// is a fact about Twitch, so it lives with the rest of the chat model.
type Role uint8

const (
	RoleSubscriber Role = 1 << iota
	RoleVIP
	RoleModerator
	RoleStaff
	RoleBroadcaster
)

// RoleFromBadgeSet returns the role a badge set grants, or 0 for a badge
// that grants none (partner, turbo, bits, ...). Set IDs are matched without
// surrounding whitespace and case. Founder grants RoleSubscriber; admin and
// global_mod grant RoleStaff.
func RoleFromBadgeSet(setID string) Role {
	switch strings.ToLower(strings.TrimSpace(setID)) {
	case "broadcaster":
		return RoleBroadcaster
	case "moderator":
		return RoleModerator
	case "vip":
		return RoleVIP
	case "subscriber", "founder":
		return RoleSubscriber
	case "staff", "admin", "global_mod":
		return RoleStaff
	default:
		return 0
	}
}

// Highest returns the highest-precedence role in r, or 0 when r is empty.
func (r Role) Highest() Role {
	if r == 0 {
		return 0
	}
	return 1 << (bits.Len8(uint8(r)) - 1)
}

// BadgeSetID returns the canonical badge set of r's highest role, or ""
// when r is empty. It is the set a renderer looks up to draw that role.
func (r Role) BadgeSetID() string {
	switch r.Highest() {
	case RoleBroadcaster:
		return "broadcaster"
	case RoleStaff:
		return "staff"
	case RoleModerator:
		return "moderator"
	case RoleVIP:
		return "vip"
	case RoleSubscriber:
		return "subscriber"
	default:
		return ""
	}
}
