package widget

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/render"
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

// MentionStrip renders the @mention suggestion strip in palette's colors:
// the candidate at selected is highlighted, each entry carries its role
// glyph, and a trailing hint names the key that accepts it. It returns nil
// when there are no candidates.
func MentionStrip(matches []*timeline.Chatter, selected int, palette theme.Palette) []Run {
	if len(matches) == 0 {
		return nil
	}
	segments := []Run{{Text: "@", Foreground: palette.Accent, Bold: true}}
	for i, entry := range matches {
		if i > 0 {
			segments = append(segments, Run{Text: " ", Foreground: palette.Muted})
		}
		label := entry.Name()
		if mention := entry.MentionName(); mention != label {
			label += " (" + mention + ")" // what tab inserts, e.g. 田中 (tanaka)
		}
		if glyph := mentionRoleGlyph(entry.Roles); glyph != "" {
			label = glyph + label
		}
		if i == selected {
			segments = append(segments, Run{Text: "[" + label + "]", Foreground: palette.Accent, Bold: true})
			continue
		}
		segments = append(segments, Run{Text: label, Foreground: palette.Muted})
	}
	return append(segments, Run{Text: "  tab", Foreground: palette.Muted, Italic: true})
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
