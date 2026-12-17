package widget

import (
	"bytes"
	"context"
	"errors"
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

func TestWidgetCredentialRedactionNilAndRecorderSegment(t *testing.T) {
	if got := helixSafeDetail(nil); got != "" {
		t.Fatalf("helixSafeDetail(nil) = %q, want empty", got)
	}
	if got := redactCredentialText("err \x1boauth:tok\x07"); strings.Contains(got, "tok") || strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("redactCredentialText = %q, want controls stripped and token redacted", got)
	}
	tokens := theme.For(theme.DefaultPalette())
	runs := recorderSegment(true, errors.New("write \x1boauth:secret-token"), tokens)
	if len(runs) == 0 || strings.Contains(runs[0].Text, "secret-token") || strings.Contains(runs[0].Text, "\x1b") {
		t.Fatalf("recorderSegment leaked secret or control: %+v", runs)
	}
}

func TestRenderRunsUnpaddedStopsOnUnfittablePiece(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())

	line, used := RenderRunsUnpadded(2, tokens.Surface,
		Run{Text: "a", Foreground: tokens.Text},
		Run{Text: "日", Foreground: tokens.Text},
		Run{Text: "b", Foreground: tokens.Text},
	)
	if got := ansi.Strip(line); got != "a" || used != 1 {
		t.Fatalf("RenderRunsUnpadded = (%q, %d), want (\"a\", 1)", got, used)
	}

	line, used = RenderRunsUnpadded(3, tokens.Surface,
		Run{Text: "a", Foreground: tokens.Text},
		Run{Text: "", Foreground: tokens.Text},
		Run{Text: "b", Foreground: tokens.Text},
	)
	if got := ansi.Strip(line); got != "ab" || used != 2 {
		t.Fatalf("RenderRunsUnpadded with empty piece = (%q, %d), want (\"ab\", 2)", got, used)
	}
}

func TestPadFormLinesAndPadPaneLinesNonPositiveHeight(t *testing.T) {
	for _, height := range []int{0, -1, -10} {
		if got := PadFormLines([]FormLine{{Text: "a"}}, 10, height); got != nil {
			t.Fatalf("PadFormLines(height=%d) = %#v, want nil", height, got)
		}
		if got := PadPaneLines([]string{"a"}, 10, height); got != nil {
			t.Fatalf("PadPaneLines(height=%d) = %#v, want nil", height, got)
		}
	}
}
