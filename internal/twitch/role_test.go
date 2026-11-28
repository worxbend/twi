package twitch_test

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func TestRoleFromBadgeSet(t *testing.T) {
	tests := []struct {
		setID string
		want  twitch.Role
	}{
		{setID: "broadcaster", want: twitch.RoleBroadcaster},
		{setID: "moderator", want: twitch.RoleModerator},
		{setID: "vip", want: twitch.RoleVIP},
		{setID: "subscriber", want: twitch.RoleSubscriber},
		{setID: "founder", want: twitch.RoleSubscriber},
		{setID: "staff", want: twitch.RoleStaff},
		{setID: "admin", want: twitch.RoleStaff},
		{setID: "global_mod", want: twitch.RoleStaff},
		{setID: " Moderator ", want: twitch.RoleModerator},
		{setID: "VIP", want: twitch.RoleVIP},
		{setID: "partner", want: 0},
		{setID: "turbo", want: 0},
		{setID: "sub-gifter", want: 0},
		{setID: "", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.setID, func(t *testing.T) {
			if got := twitch.RoleFromBadgeSet(tt.setID); got != tt.want {
				t.Fatalf("RoleFromBadgeSet(%q) = %v, want %v", tt.setID, got, tt.want)
			}
		})
	}
}

func TestRoleHighest(t *testing.T) {
	tests := []struct {
		name  string
		roles twitch.Role
		want  twitch.Role
	}{
		{name: "none", roles: 0, want: 0},
		{name: "single role", roles: twitch.RoleVIP, want: twitch.RoleVIP},
		{name: "broadcaster outranks staff", roles: twitch.RoleBroadcaster | twitch.RoleStaff, want: twitch.RoleBroadcaster},
		{name: "staff outranks moderator", roles: twitch.RoleStaff | twitch.RoleModerator, want: twitch.RoleStaff},
		{name: "moderator outranks vip", roles: twitch.RoleModerator | twitch.RoleVIP, want: twitch.RoleModerator},
		{name: "vip outranks subscriber", roles: twitch.RoleVIP | twitch.RoleSubscriber, want: twitch.RoleVIP},
		{
			name:  "all roles",
			roles: twitch.RoleSubscriber | twitch.RoleVIP | twitch.RoleModerator | twitch.RoleStaff | twitch.RoleBroadcaster,
			want:  twitch.RoleBroadcaster,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.roles.Highest(); got != tt.want {
				t.Fatalf("Highest() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRoleBadgeSetID(t *testing.T) {
	tests := []struct {
		name  string
		roles twitch.Role
		want  string
	}{
		{name: "none", roles: 0, want: ""},
		{name: "broadcaster", roles: twitch.RoleBroadcaster, want: "broadcaster"},
		{name: "staff", roles: twitch.RoleStaff, want: "staff"},
		{name: "moderator", roles: twitch.RoleModerator, want: "moderator"},
		{name: "vip", roles: twitch.RoleVIP, want: "vip"},
		{name: "subscriber", roles: twitch.RoleSubscriber, want: "subscriber"},
		{name: "several roles name the highest", roles: twitch.RoleModerator | twitch.RoleSubscriber, want: "moderator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.roles.BadgeSetID(); got != tt.want {
				t.Fatalf("BadgeSetID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRoleBadgeSetIDRoundTrips(t *testing.T) {
	for _, role := range []twitch.Role{
		twitch.RoleSubscriber, twitch.RoleVIP, twitch.RoleModerator, twitch.RoleStaff, twitch.RoleBroadcaster,
	} {
		if got := twitch.RoleFromBadgeSet(role.BadgeSetID()); got != role {
			t.Fatalf("RoleFromBadgeSet(%q) = %v, want %v", role.BadgeSetID(), got, role)
		}
	}
}
