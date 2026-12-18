package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// badgeRoleCase pins what one message's badges mean to the roster, the
// role filter and the mention strip (FEAT-019). The three sites read the
// same badges, so one table keeps them from drifting apart.
type badgeRoleCase struct {
	name       string
	badges     []twitch.Badge
	wantLabel  string
	wantMonths int
	wantFilter bool
	// wantGlyphSet is the badge set whose glyph the mention strip shows,
	// or "" for no glyph.
	wantGlyphSet string
}

var badgeRoleCases = []badgeRoleCase{
	{name: "no badges"},
	{name: "unknown set", badges: []twitch.Badge{{SetID: "partner", ID: "1"}, {SetID: "turbo", ID: "1"}}},
	{name: "broadcaster", badges: []twitch.Badge{{SetID: "broadcaster", ID: "1"}}, wantLabel: "broadcaster", wantFilter: true, wantGlyphSet: "broadcaster"},
	{name: "moderator", badges: []twitch.Badge{{SetID: "moderator", ID: "1"}}, wantLabel: "mod", wantFilter: true, wantGlyphSet: "moderator"},
	{name: "vip", badges: []twitch.Badge{{SetID: "vip", ID: "1"}}, wantLabel: "vip", wantFilter: true, wantGlyphSet: "vip"},
	{name: "subscriber", badges: []twitch.Badge{{SetID: "subscriber", ID: "12", Info: "26"}}, wantLabel: "sub", wantMonths: 26, wantGlyphSet: "subscriber"},
	{name: "founder counts as subscriber", badges: []twitch.Badge{{SetID: "founder", ID: "0", Info: "3"}}, wantLabel: "sub", wantMonths: 3, wantGlyphSet: "subscriber"},
	{name: "staff", badges: []twitch.Badge{{SetID: "staff", ID: "1"}}, wantLabel: "staff", wantGlyphSet: "staff"},
	{name: "admin counts as staff", badges: []twitch.Badge{{SetID: "admin", ID: "1"}}, wantLabel: "staff", wantGlyphSet: "staff"},
	{name: "global mod counts as staff", badges: []twitch.Badge{{SetID: "global_mod", ID: "1"}}, wantLabel: "staff", wantGlyphSet: "staff"},
	{name: "set id is trimmed and case folded", badges: []twitch.Badge{{SetID: " Moderator ", ID: "1"}}, wantLabel: "mod", wantFilter: true, wantGlyphSet: "moderator"},
	{name: "broadcaster outranks staff", badges: []twitch.Badge{{SetID: "staff", ID: "1"}, {SetID: "broadcaster", ID: "1"}}, wantLabel: "broadcaster", wantFilter: true, wantGlyphSet: "broadcaster"},
	{name: "staff outranks moderator", badges: []twitch.Badge{{SetID: "moderator", ID: "1"}, {SetID: "admin", ID: "1"}}, wantLabel: "staff", wantFilter: true, wantGlyphSet: "staff"},
	{name: "moderator outranks vip", badges: []twitch.Badge{{SetID: "vip", ID: "1"}, {SetID: "moderator", ID: "1"}}, wantLabel: "mod", wantFilter: true, wantGlyphSet: "moderator"},
	{name: "vip outranks subscriber", badges: []twitch.Badge{{SetID: "subscriber", ID: "1", Info: "4"}, {SetID: "vip", ID: "1"}}, wantLabel: "vip", wantMonths: 4, wantFilter: true, wantGlyphSet: "vip"},
	{name: "longest tenure wins", badges: []twitch.Badge{{SetID: "founder", ID: "0", Info: "30"}, {SetID: "subscriber", ID: "1", Info: "3"}}, wantLabel: "sub", wantMonths: 30, wantGlyphSet: "subscriber"},
	{name: "tenure is trimmed", badges: []twitch.Badge{{SetID: "subscriber", ID: "1", Info: " 12 "}}, wantLabel: "sub", wantMonths: 12, wantGlyphSet: "subscriber"},
	{name: "unparsable tenure is unknown", badges: []twitch.Badge{{SetID: "subscriber", ID: "1", Info: "x"}}, wantLabel: "sub", wantGlyphSet: "subscriber"},
	{name: "tenure only from subscriber badges", badges: []twitch.Badge{{SetID: "moderator", ID: "1", Info: "5"}}, wantLabel: "mod", wantFilter: true, wantGlyphSet: "moderator"},
}

func TestBadgeRolesInRoster(t *testing.T) {
	for _, tt := range badgeRoleCases {
		t.Run(tt.name, func(t *testing.T) {
			roster := timeline.NewRoster()
			roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "alice", Timestamp: time.Now(), Badges: tt.badges})
			entry, ok := roster.Lookup("alice")
			if !ok {
				t.Fatal("lookup(alice) not found")
			}
			if got := entry.RoleLabel(); got != tt.wantLabel {
				t.Fatalf("RoleLabel = %q, want %q", got, tt.wantLabel)
			}
			if entry.SubscribedMonths != tt.wantMonths {
				t.Fatalf("SubscribedMonths = %d, want %d", entry.SubscribedMonths, tt.wantMonths)
			}
		})
	}
}

func TestBadgeRolesInRoleFilter(t *testing.T) {
	for _, tt := range badgeRoleCases {
		t.Run(tt.name, func(t *testing.T) {
			message := twitch.ChatMessage{AuthorLogin: "alice", Badges: tt.badges}
			traits := timeline.ClassifyMessage(message, timeline.MentionTarget(""))
			filters := timeline.MessageFilterSet(timeline.MessageFilterRoles)
			got := filters.Matches(traits)
			if got != tt.wantFilter {
				t.Fatalf("role filter match = %v, want %v", got, tt.wantFilter)
			}
		})
	}
}

func TestBadgeRolesInMentionStrip(t *testing.T) {
	for _, tt := range badgeRoleCases {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "alpha", config.Default(), nil)
			h.resize(90, 22)
			h.press(tea.KeyPressMsg{Code: tea.KeyTab})
			h.channel("alpha").roster.ObserveMessage(twitch.ChatMessage{
				AuthorLogin: "alice", Timestamp: time.Now(), Badges: tt.badges,
			})

			pressText(h, "hi @al")

			glyph := ""
			if tt.wantGlyphSet != "" {
				glyph, _ = render.BadgeGlyph(tt.wantGlyphSet)
			}
			if want := " " + glyph + "alice "; !strings.Contains(h.view(), want) {
				t.Fatalf("mention strip does not show %q:\n%s", want, h.view())
			}
		})
	}
}
