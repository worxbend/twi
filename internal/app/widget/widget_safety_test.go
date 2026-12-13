package widget

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

type secretPanicStore struct{}

func (secretPanicStore) Save(config.UIPreferences) error {
	panic("access_token=fake-secret-token-value")
}

func TestPreferenceSavingFlushRedactsPanicAndLogsStack(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	saving := NewPreferenceSaving(secretPanicStore{})
	_ = saving.Save("layout", config.Default().UI)
	err := saving.Flush(context.Background(), config.Default().UI)
	if err == nil || err.Error() != "internal error" {
		t.Fatalf("Flush() = %v, want internal error", err)
	}
	logged := logs.String()
	if strings.Contains(logged, "fake-secret-token-value") {
		t.Fatalf("panic log leaked secret value: %q", logged)
	}
	if !strings.Contains(logged, "[redacted]") {
		t.Fatalf("panic log missing redaction marker: %q", logged)
	}
	if !strings.Contains(logged, "stack=") {
		t.Fatalf("panic log missing stack trace: %q", logged)
	}
}

func TestZeroActivityLogMembershipBurstDoesNotOverwriteFirstEntry(t *testing.T) {
	var log ActivityLog
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for i := range MembershipActivityBurst + 4 {
		log.RecordMembership("alpha", twitch.MembershipEvent{
			Type:  twitch.MembershipJoin,
			Login: "viewer" + string(rune('a'+i)),
			At:    at.Add(time.Duration(i) * time.Millisecond),
		})
	}
	wantLen := MembershipActivityBurst + 1
	if len(log.Entries) != wantLen {
		t.Fatalf("len(Entries) = %d, want %d", len(log.Entries), wantLen)
	}
	if log.Entries[0].Text != "viewera joined" {
		t.Fatalf("Entries[0].Text = %q, want %q", log.Entries[0].Text, "viewera joined")
	}
	if got := log.Entries[wantLen-1].Text; got != "+4 more joined/left" {
		t.Fatalf("summary = %q, want %q", got, "+4 more joined/left")
	}
}

func TestActivityLogAddTrimZeroesVacatedTailSlots(t *testing.T) {
	var log ActivityLog
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for i := range MaxActivityEntries + 5 {
		log.Add(ActivityEntry{Kind: ActivityIRCEvent, Text: "event", At: at.Add(time.Duration(i) * time.Second)})
	}
	if len(log.Entries) != MaxActivityEntries {
		t.Fatalf("len(Entries) = %d, want %d", len(log.Entries), MaxActivityEntries)
	}
	backing := log.Entries[:cap(log.Entries)]
	for idx := len(log.Entries); idx < len(backing); idx++ {
		if backing[idx] != (ActivityEntry{}) {
			t.Fatalf("vacated slot %d retained non-zero entry: %+v", idx, backing[idx])
		}
	}
}

func TestZeroSystemNotificationsIsSafeOnAdmitAndRelease(t *testing.T) {
	var notifications SystemNotifications
	n := SystemNotification{Title: "Raid in #alpha", Body: "10 raiders", Channel: "alpha", EventID: "raid"}

	if got, ok := notifications.Release(SystemNotificationFlushMsg{Held: n}); ok || got != (SystemNotification{}) {
		t.Fatalf("Release on zero value = (%+v, %v), want zero false", got, ok)
	}
	delivered, ok, flush := notifications.Admit(n)
	if !ok || flush != nil || delivered.Title != n.Title {
		t.Fatalf("first Admit = (%+v, %v, %v), want immediate delivery", delivered, ok, flush)
	}
	_, ok, flush = notifications.Admit(n)
	if ok || flush == nil {
		t.Fatalf("second Admit inside window = (ok=%v, flush=%v), want held with flush cmd", ok, flush)
	}
}

func TestStyleLineSpansWideClustersAndSpans(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	base := Run{Foreground: tokens.Muted, Background: tokens.Track}
	pill := Run{Foreground: tokens.OnAccent, Background: tokens.Accent, Bold: true}
	other := Run{Foreground: tokens.Text, Background: tokens.Track, Bold: true}

	if got := StyleLineSpans("hello", 0, base); got != "" {
		t.Fatalf("width=0 returned %q, want empty", got)
	}

	line := " *1:視聴  #alpha"
	styled := StyleLineSpans(line, 20, base,
		LineSpan{Start: 0, End: 9, Piece: pill},
		LineSpan{Start: 10, End: 16, Piece: other},
	)
	if got := lipgloss.Width(styled); got != 20 {
		t.Fatalf("styled width = %d, want 20: %q", got, styled)
	}
	if stripped, want := ansi.Strip(styled), termtext.Fit(line, 20); stripped != want {
		t.Fatalf("stripped = %q, want %q", stripped, want)
	}
	if !strings.Contains(styled, "*1:視聴") || !strings.Contains(styled, "#alpha") {
		t.Fatalf("styled broke contiguous labels: %q", styled)
	}
}
