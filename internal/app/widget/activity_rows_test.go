package widget

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

func membershipEntry(channel string, kind twitch.MembershipType, login string) ActivityEntry {
	verb := " joined"
	if kind == twitch.MembershipPart {
		verb = " left"
	}
	return ActivityEntry{Kind: ActivityMembership, Channel: channel, Membership: kind, Actor: login, Text: login + verb}
}

func rowTexts(rows []ActivityRow) []string {
	texts := make([]string, 0, len(rows))
	for _, row := range rows {
		texts = append(texts, row.Text())
	}
	return texts
}

// TestActivityRowsCollapsesMembershipRuns pins what ends a run: another
// membership kind, another channel, any other event, and a burst summary,
// which stands for joins and leaves alike. A run of one keeps the name.
func TestActivityRowsCollapsesMembershipRuns(t *testing.T) {
	join := func(channel, login string) ActivityEntry {
		return membershipEntry(channel, twitch.MembershipJoin, login)
	}
	part := func(channel, login string) ActivityEntry {
		return membershipEntry(channel, twitch.MembershipPart, login)
	}
	follow := ActivityEntry{Kind: ActivityFollow, Text: "fan followed"}
	burst := ActivityEntry{Kind: ActivityMembership, Channel: "alpha", Text: "+40 more joined/left"}
	cases := []struct {
		name    string
		entries []ActivityEntry
		want    []string
	}{
		{"run", []ActivityEntry{join("alpha", "a"), join("alpha", "b"), join("alpha", "c")}, []string{"+3 joined"}},
		{"leaves", []ActivityEntry{part("alpha", "a"), part("alpha", "b")}, []string{"−2 left"}},
		{"singleton keeps the name", []ActivityEntry{join("alpha", "a")}, []string{"a joined"}},
		{"broken by another kind", []ActivityEntry{join("alpha", "a"), join("alpha", "b"), part("alpha", "c"), join("alpha", "d")},
			[]string{"+2 joined", "c left", "d joined"}},
		{"broken by another channel", []ActivityEntry{join("alpha", "a"), join("beta", "b"), join("beta", "c")},
			[]string{"a joined", "+2 joined"}},
		{"broken by another event", []ActivityEntry{join("alpha", "a"), follow, join("alpha", "b")},
			[]string{"a joined", "fan followed", "b joined"}},
		{"burst summary stands alone", []ActivityEntry{join("alpha", "a"), join("alpha", "b"), burst, burst},
			[]string{"+2 joined", "+40 more joined/left", "+40 more joined/left"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.entries)
			rows := ActivityRows(nil, tc.entries, 10)
			if got := rowTexts(rows); !slices.Equal(got, tc.want) {
				t.Fatalf("rows = %q, want %q", got, tc.want)
			}
			if !slices.Equal(tc.entries, before) {
				t.Fatalf("ActivityRows changed the log: %+v, want %+v", tc.entries, before)
			}
		})
	}
}

// TestActivityRowsKeepsNewestRows pins the limit: it counts rows, not
// entries, and keeps the newest ones, oldest first, after what dst holds.
func TestActivityRowsKeepsNewestRows(t *testing.T) {
	entries := []ActivityEntry{
		{Kind: ActivityFollow, Text: "one followed"},
		membershipEntry("alpha", twitch.MembershipJoin, "a"),
		membershipEntry("alpha", twitch.MembershipJoin, "b"),
		{Kind: ActivityCheer, Text: "two cheered 5 bits"},
		membershipEntry("alpha", twitch.MembershipJoin, "c"),
		membershipEntry("alpha", twitch.MembershipJoin, "d"),
		membershipEntry("alpha", twitch.MembershipJoin, "e"),
	}
	rows := ActivityRows([]ActivityRow{{Entry: entries[0], Count: 1}}, entries, 2)
	if got, want := rowTexts(rows), []string{"one followed", "two cheered 5 bits", "+3 joined"}; !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	if rows[2].Count != 3 || rows[2].Entry.Actor != "e" {
		t.Fatalf("run row = %+v, want the newest entry standing for 3", rows[2])
	}
	if got := ActivityRows(nil, entries, 0); len(got) != 0 {
		t.Fatalf("limit 0 rows = %q, want none", rowTexts(got))
	}
}

func testActivityLook(width int) (ActivityLook, theme.Tokens) {
	tokens := theme.For(theme.Presets()["claude"])
	inks := NewActivityInks(&tokens)
	return ActivityLook{Inks: &inks, Width: width, ActiveChannel: "alpha"}, tokens
}

// TestActivityLineTagsOnlyBackgroundChannels pins the channel tag: none on
// a row from the channel chat shows, and on a background channel's row
// "#channel" in tagColor, at most 8 cells and a quarter of the row, cut with
// "…", and dropped when that leaves fewer than 3 cells.
func TestActivityLineTagsOnlyBackgroundChannels(t *testing.T) {
	entry := ActivityEntry{Kind: ActivityFollow, Channel: "alpha", Text: "fan followed"}
	cases := []struct {
		name, channel string
		width         int
		want          string
	}{
		{"active channel", "alpha", 40, " fan followed"},
		{"active channel in another case", "Alpha", 40, " fan followed"},
		{"no channel", "", 40, " fan followed"},
		{"cut to 8 cells", "synthwave", 40, " #synthw… fan followed"},
		{"cut to a quarter of the row", "synthwave", 24, " #synt… fan followed"},
		{"short name whole", "ab", 40, " #ab fan followed"},
		{"no room for a tag", "synthwave", 11, " fan follo…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			look, tokens := testActivityLook(tc.width)
			entry.Channel = tc.channel
			line := look.Line(ActivityRow{Entry: entry, Count: 1}, "#ff8800")
			if got := strings.TrimRight(ansi.Strip(line), " "); !strings.HasSuffix(got, tc.want) {
				t.Fatalf("row = %q, want it to end with %q", got, tc.want)
			}
			tagged := strings.Contains(tc.want, "#")
			if tagged != strings.Contains(line, NewInk("#ff8800", tokens.Surface, false).prefix) {
				t.Fatalf("tag colored = %v, want %v:\n%q", !tagged, tagged, line)
			}
		})
	}
}

// TestActivityLineCutsWithEllipsis sweeps widths: every row is exactly its
// width, and text that does not fit ends with "…" instead of stopping
// mid-word. A cut that lands on a space trims it: "raid from…".
func TestActivityLineCutsWithEllipsis(t *testing.T) {
	entry := ActivityEntry{
		Kind: ActivityIRCEvent, Channel: "synthwave", Actor: "synthwave", Text: "raid from synthwave with 12 viewers",
		At: time.Date(2026, 8, 1, 20, 20, 0, 0, time.Local),
	}
	for width := 1; width <= 60; width++ {
		look, _ := testActivityLook(width)
		line := look.Line(ActivityRow{Entry: entry, Count: 1}, "#ff8800")
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf("width %d: row is %d cells: %q", width, got, ansi.Strip(line))
		}
		text := strings.TrimRight(ansi.Strip(line), " ")
		if width >= 2 && !strings.HasSuffix(text, entry.Text) && !strings.HasSuffix(text, "…") {
			t.Fatalf("width %d: row %q is cut without an ellipsis", width, text)
		}
		if strings.HasSuffix(text, "  …") {
			t.Fatalf("width %d: row %q keeps a space before the ellipsis", width, text)
		}
	}
	look, _ := testActivityLook(28)
	if got := strings.TrimRight(ansi.Strip(look.Line(ActivityRow{Entry: entry, Count: 1}, "")), " "); got != " 20:20 ★ #synth… raid from…" {
		t.Fatalf("row = %q, want the space before the cut trimmed", got)
	}
}

// TestActivityLineElevatesLoudEvents pins the tiers: a cheer or Twitch
// event draws a bold glyph and a bold actor, even one the cut shortens; a
// follow keeps its color but no bold; joins and leaves are muted throughout.
func TestActivityLineElevatesLoudEvents(t *testing.T) {
	look, tokens := testActivityLook(40)
	styled := func(text, color string, bold bool) string { return StyledText(text, color, tokens.Surface, bold) }
	cheer := ActivityRow{Entry: ActivityEntry{Kind: ActivityCheer, Actor: "nova_dev", Text: "nova_dev cheered 500 bits"}, Count: 1}
	if line := look.Line(cheer, ""); !strings.Contains(line, styled(" ◈", tokens.WarningText, true)) ||
		!strings.Contains(line, styled("nova_dev", tokens.Text, true)) {
		t.Fatalf("cheer row lacks a bold glyph and a bold actor:\n%q", line)
	}
	cut := cheer
	cut.Entry.Text = "a prefix that is thirty chars nova_dev cheered"
	if line := look.Line(cut, ""); !strings.Contains(line, styled("nova_d", tokens.Text, true)) {
		t.Fatalf("cut cheer row does not bold the visible part of the actor:\n%q", line)
	}
	follow := ActivityRow{Entry: ActivityEntry{Kind: ActivityFollow, Actor: "fan", Text: "fan followed"}, Count: 1}
	if line := look.Line(follow, ""); !strings.Contains(line, styled(" ♥", tokens.SuccessText, false)) ||
		strings.Contains(line, styled("fan", tokens.Text, true)) {
		t.Fatalf("follow row is not plain:\n%q", line)
	}
	joins := ActivityRow{Entry: membershipEntry("alpha", twitch.MembershipJoin, "a"), Count: 5}
	if line := look.Line(joins, ""); !strings.Contains(line, styled(" →", tokens.MutedText, false)) ||
		!strings.Contains(line, styled(" +5 joined", tokens.MutedText, false)) {
		t.Fatalf("join run is not muted:\n%q", line)
	}
	leave := ActivityRow{Entry: membershipEntry("alpha", twitch.MembershipPart, "a"), Count: 1}
	if line := look.Line(leave, ""); !strings.Contains(line, styled(" ←", tokens.MutedText, false)) ||
		!strings.Contains(line, styled(" a left", tokens.MutedText, false)) {
		t.Fatalf("leave row is not muted with its name:\n%q", line)
	}
}

// TestWriteInkDrawsStyledTextBytes holds WriteInk to the bytes Write draws,
// for colored, uncolored and bold styles and for text with a tab.
func TestWriteInkDrawsStyledTextBytes(t *testing.T) {
	for _, tc := range []struct {
		foreground, background string
		bold                   bool
		text                   string
	}{
		{"#ff8800", "#101010", false, "plain"},
		{"#ff8800", "#101010", true, "bold"},
		{"", "#101010", false, "background only"},
		{"", "", false, "no style"},
		{"#ff8800", "#101010", false, "tab\there"},
	} {
		want := StyledLine{Width: 20, Background: tc.background}
		want.Write(tc.text, tc.foreground, tc.bold)
		got := StyledLine{Width: 20, Background: tc.background}
		got.WriteInk(tc.text, NewInk(tc.foreground, tc.background, tc.bold))
		if got.String() != want.String() || got.Used != want.Used {
			t.Fatalf("%q: WriteInk = %q (%d cells), Write = %q (%d cells)", tc.text, got.String(), got.Used, want.String(), want.Used)
		}
	}
}
