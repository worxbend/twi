package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMembershipEventsFeedRosterAndActivityLog(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 120, 24
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)

	updated, _ := model.Update(chatClientMembershipMsg{ok: true, membership: twitch.MembershipEvent{
		Type: twitch.MembershipJoin, Channel: "alpha", Login: "newviewer", At: at,
	}})
	model = updated.(shellModel)

	entry, ok := activeChannelState(model).roster.Lookup("newviewer")
	if !ok || !entry.Present {
		t.Fatalf("join did not mark chatter present: found=%v", ok)
	}
	if len(model.activity.Entries) != 1 || !strings.Contains(model.activity.Entries[0].Text, "newviewer joined") {
		t.Fatalf("activity log = %+v, want a 'newviewer joined' entry", model.activity.Entries)
	}
	if model.activity.Entries[0].Kind != activityMembership {
		t.Fatalf("activity kind = %q, want %q", model.activity.Entries[0].Kind, activityMembership)
	}

	updated, _ = model.Update(chatClientMembershipMsg{ok: true, membership: twitch.MembershipEvent{
		Type: twitch.MembershipPart, Channel: "alpha", Login: "newviewer", At: at.Add(time.Second),
	}})
	model = updated.(shellModel)
	if entry, _ = activeChannelState(model).roster.Lookup("newviewer"); entry.Present {
		t.Fatal("part did not clear presence")
	}
	if len(model.activity.Entries) != 2 || !strings.Contains(model.activity.Entries[1].Text, "newviewer left") {
		t.Fatalf("activity log = %+v, want a 'newviewer left' entry", model.activity.Entries)
	}
}

func TestMembershipBurstCollapsesIntoOneSummaryRow(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)

	const joins = 40
	for i := 0; i < joins; i++ {
		applyMembershipEvent(&model, twitch.MembershipEvent{
			Type:    twitch.MembershipJoin,
			Channel: "alpha",
			Login:   "viewer" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			At:      at.Add(time.Duration(i) * time.Millisecond),
		})
	}

	// The first few are logged individually, the rest collapse into one row
	// that is rewritten in place - so a reconnect burst costs a bounded
	// number of lines rather than one per join.
	want := membershipActivityBurst + 1
	if got := len(model.activity.Entries); got != want {
		t.Fatalf("activity log rows after %d joins = %d, want %d", joins, got, want)
	}
	summary := model.activity.Entries[len(model.activity.Entries)-1].Text
	if !strings.Contains(summary, "more joined/left") {
		t.Fatalf("last row = %q, want a collapsed burst summary", summary)
	}
	if !strings.Contains(summary, "35") {
		t.Fatalf("summary = %q, want it to report the 35 collapsed events", summary)
	}
}

func TestChatPaneTitleAlwaysShowsActiveChatterCount(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 100, 24

	// Without membership the count is marked approximate.
	if got := ansi.Strip(model.View().Content); !strings.Contains(got, "👥 ~") {
		t.Fatalf("chat title missing approximate chatter count:\n%s", got)
	}

	updated, _ := model.Update(chatClientMembershipMsg{ok: true, membership: twitch.MembershipEvent{
		Type: twitch.MembershipJoin, Channel: "alpha", Login: "viewer-one", At: time.Now(),
	}})
	model = updated.(shellModel)

	// Once membership arrives the count becomes exact and drops the "~".
	view := ansi.Strip(model.View().Content)
	if !strings.Contains(view, "👥 1") || strings.Contains(view, "👥 ~") {
		t.Fatalf("chat title should show an exact count once membership is seen:\n%s", view)
	}
}

func TestClosedMembershipStreamDoesNotReportDisconnect(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	before := activeChannelState(model).status.Status

	// Twitch stops sending membership for busy channels; that must not be
	// mistaken for the chat connection dropping.
	updated, cmd := model.Update(chatClientMembershipMsg{ok: false})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("closed membership stream returned command %#v, want nil", cmd)
	}
	if got := activeChannelState(model).status.Status; got != before {
		t.Fatalf("connection status = %v, want it unchanged at %v", got, before)
	}
}

// Twitch never echoes a user's own PRIVMSG back, so twi renders its own sent
// messages from a local echo. Without USERSTATE badges that echo is the one
// place in chat where the user's own broadcaster/mod badge is missing.
func TestOwnBadgesFromUserStateAppearOnLocalEcho(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Twitch.Username = "streamerguy"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 100, 24

	updated, _ := model.Update(chatClientUserStateMsg{ok: true, state: twitch.UserState{
		Channel:     "alpha",
		AuthorLogin: "streamerguy",
		DisplayName: "StreamerGuy",
		AuthorColor: "#ff0000",
		Badges:      []twitch.Badge{{SetID: "broadcaster", ID: "1"}},
	}})
	model = updated.(shellModel)

	echo := localEchoMessage(model, queuedComposerSend{ID: 1, Text: "hello"}, livechat.SendResult{}, "alpha")
	if len(echo.Badges) != 1 || echo.Badges[0].SetID != "broadcaster" {
		t.Fatalf("local echo badges = %+v, want the broadcaster badge from USERSTATE", echo.Badges)
	}
	if echo.DisplayName != "StreamerGuy" {
		t.Fatalf("local echo display name = %q, want StreamerGuy from USERSTATE", echo.DisplayName)
	}
	if echo.AuthorColor != "#ff0000" {
		t.Fatalf("local echo color = %q, want #ff0000 from USERSTATE", echo.AuthorColor)
	}
}

func TestUserStateRecordsOwnRoleWithoutInventingMessages(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Twitch.Username = "streamerguy"
	model := newMockModel("alpha", cfg)

	updated, _ := model.Update(chatClientUserStateMsg{ok: true, state: twitch.UserState{
		Channel:     "alpha",
		AuthorLogin: "streamerguy",
		DisplayName: "StreamerGuy",
		Badges:      []twitch.Badge{{SetID: "broadcaster", ID: "1"}},
	}})
	model = updated.(shellModel)

	entry, ok := activeChannelState(model).roster.Lookup("streamerguy")
	if !ok {
		t.Fatal("USERSTATE did not add the user to the roster")
	}
	if got := entry.RoleLabel(); got != "broadcaster" {
		t.Fatalf("own role = %q, want broadcaster", got)
	}
	// USERSTATE is not a message; the tally must not claim otherwise.
	if entry.Messages != 0 {
		t.Fatalf("Messages = %d after USERSTATE alone, want 0", entry.Messages)
	}
}

func TestClosedUserStateStreamIsNotAFailure(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	before := activeChannelState(model).status.Status

	updated, cmd := model.Update(chatClientUserStateMsg{ok: false})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("closed USERSTATE stream returned command %#v, want nil", cmd)
	}
	if got := activeChannelState(model).status.Status; got != before {
		t.Fatalf("connection status = %v, want it unchanged at %v", got, before)
	}
}

func TestActiveChatterLabelExcludesStaleSpeakersWhenAnimationOff(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 30, 0, 0, time.UTC)
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, &appFakeClock{now: now})
	roster := h.channel("alpha").roster
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "recent", Timestamp: now.Add(-time.Minute)})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "stale", Timestamp: now.Add(-30 * time.Minute)})

	if got, want := activeChatterLabel(h.m), "👥 ~1"; got != want {
		t.Fatalf("activeChatterLabel() = %q, want %q (stale speaker must not be counted with animation off)", got, want)
	}
}
