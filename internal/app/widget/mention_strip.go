package widget

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// MentionPrefix returns the @mention word the caret sits in, without its
// leading "@".
//
// The composer is append-only (the caret is always at the end of the draft),
// so this only has to inspect the trailing word. The "@" must start a word,
// so an email-like "a@b" never triggers completion.
func MentionPrefix(draft string) (string, bool) {
	before, prefix, ok := strings.CutLast(draft, "@")
	if !ok {
		return "", false
	}
	if before != "" {
		last, _ := utf8.DecodeLastRuneInString(before)
		if !unicode.IsSpace(last) {
			return "", false
		}
	}
	for _, r := range prefix {
		if !twitch.IsMentionRune(r) {
			return "", false
		}
	}
	return prefix, true
}

// MentionChips renders the @mention suggestions for a row room cells wide:
// an "@" lead, one chip per candidate, and a tab keycap. The selected chip
// is solid Accent with selectedFG text in bold, the others plain text on
// the raised fill. Chips that do not fit are left out whole, keeping the selected
// one; the keycap goes before a chip does. It returns nil when there are no
// candidates.
func MentionChips(matches []*timeline.Chatter, selected, room int, tokens theme.Tokens, selectedFG string) []Run {
	if len(matches) == 0 {
		return nil
	}
	chips := make([]Run, len(matches))
	for i, entry := range matches {
		label := entry.Name()
		if mention := entry.MentionName(); mention != label {
			label += " (" + mention + ")" // what tab inserts, e.g. 田中 (tanaka)
		}
		chips[i] = Run{Text: " " + mentionRoleGlyph(entry.Roles) + label + " ", Foreground: tokens.Text, Background: tokens.SurfaceHi}
		if i == selected {
			chips[i] = Run{Text: chips[i].Text, Foreground: selectedFG, Background: tokens.Accent, Bold: true}
		}
	}
	lead := Run{Text: "@", Foreground: tokens.AccentText, Bold: true}
	hint := []Run{{Text: "  "}, Keycap("tab", tokens)}
	first, last := chipWindow(chips, selected, room-termtext.Width(lead.Text)-runsWidth(hint))
	if first == last {
		hint = nil
		if first, last = chipWindow(chips, selected, room-termtext.Width(lead.Text)); first == last {
			last = first + 1 // the row cuts the selected chip with an ellipsis
		}
	}
	runs := append(make([]Run, 0, 2*(last-first)+3), lead)
	for _, chip := range chips[first:last] {
		runs = append(runs, Run{Text: " "}, chip)
	}
	return append(runs, hint...)
}

// chipWindow is the run of chips, each after a one-cell gap, that fits room
// and holds the selected one: as many before it as fit, then after it.
// first == last means not even the selected chip fits.
func chipWindow(chips []Run, selected, room int) (first, last int) {
	selected = min(max(selected, 0), len(chips)-1)
	width := func(from, to int) int { return runsWidth(chips[from:to]) + to - from }
	first = 0
	for first < selected && width(first, selected+1) > room {
		first++
	}
	if width(first, selected+1) > room {
		return selected, selected
	}
	last = selected + 1
	for last < len(chips) && width(first, last+1) <= room {
		last++
	}
	return first, last
}

func runsWidth(runs []Run) int {
	cells := 0
	for _, run := range runs {
		cells += termtext.Width(run.Text)
	}
	return cells
}

// mentionRoleGlyph returns the icon the message renderer draws for the badge
// of the highest role in roles, so a user reads identically in the
// suggestion strip and in chat. It returns "" when roles is empty.
func mentionRoleGlyph(roles twitch.Role) string {
	setID := roles.BadgeSetID()
	if setID == "" {
		return ""
	}
	glyph, _ := render.BadgeGlyph(setID)
	return glyph
}
