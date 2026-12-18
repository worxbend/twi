package render

import (
	"cmp"
	"strings"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// BadgeGlyphWidth is the cell width reserved for one glyph badge: the icon
// plus a single separating space.
const BadgeGlyphWidth = 2

// badgeStyle is everything the renderer knows about drawing one Twitch badge
// set. The three ways a badge can appear -- as a glyph, as a short bracketed
// label, and in whichever theme color both use -- live in one record so that
// adding a badge set means filling in one row rather than remembering to touch
// three lookups scattered across the package.
type badgeStyle struct {
	// glyph is the single-cell icon drawn in [display.BadgeModeGlyph].
	glyph string
	// shortLabel is the abbreviation drawn in fixed-width text badges, such
	// as "mod" for "moderator". An empty shortLabel means the set has no
	// accepted abbreviation, and its raw set ID is drawn instead.
	shortLabel string
	// kind is the semantic state whose token colors the badge's foreground,
	// so the badge follows the user's theme instead of a hard-coded color.
	kind theme.Kind
}

// unknownBadgeGlyph stands in for a badge set twi has never heard of, so an
// unrecognized badge still occupies its column instead of silently vanishing.
const unknownBadgeGlyph = "•"

// badgeStyles maps Twitch badge set IDs onto how twi draws them. Keys are
// lower-case; lookupBadgeStyle normalizes before matching.
//
// The glyphs are plain Unicode symbols, not Nerd Font private-use codepoints,
// so they render in an unpatched terminal font. Every one is deliberately
// width-1 under termtext so BadgeGlyphWidth stays accurate and badge columns
// line up between rows - emoji-presentation characters would be width-2 and
// break that alignment. TestBadgeStylesStayInSync enforces both properties.
//
// The colors separate authority (broadcaster, moderator) from status
// (subscriber, VIP) while keeping the icons readable as a group.
var badgeStyles = map[string]badgeStyle{
	"broadcaster": {glyph: "◉", shortLabel: "cast", kind: theme.KindError},
	"moderator":   {glyph: "⚔", shortLabel: "mod", kind: theme.KindSuccess},
	"vip":         {glyph: "◆", shortLabel: "vip", kind: theme.KindAccent},
	"subscriber":  {glyph: "★", shortLabel: "sub", kind: theme.KindWarning},
	"founder":     {glyph: "♦", shortLabel: "found", kind: theme.KindWarning},
	"staff":       {glyph: "⚙", kind: theme.KindSuccess},
	"admin":       {glyph: "⚙", kind: theme.KindSuccess},
	"global_mod":  {glyph: "⚙", kind: theme.KindSuccess},
	"partner":     {glyph: "✓", kind: theme.KindNeutral},
	"turbo":       {glyph: "↯", kind: theme.KindNeutral},
	"premium":     {glyph: "♛", kind: theme.KindWarning},
	"bits":        {glyph: "◈", kind: theme.KindNeutral},
	"bits-leader": {glyph: "◈", kind: theme.KindNeutral},
	"sub-gifter":  {glyph: "♥", kind: theme.KindWarning},
	"artist":      {glyph: "✎", kind: theme.KindAccent},
	"no_audio":    {glyph: "♪", kind: theme.KindNeutral},
	"no_video":    {glyph: "▣", kind: theme.KindNeutral},
}

// lookupBadgeStyle finds how a badge set is drawn, reporting whether twi knows
// the set at all. Set IDs arrive from Twitch tags, so the key is trimmed and
// lower-cased rather than trusted to be exactly as written in the table.
func lookupBadgeStyle(setID string) (badgeStyle, bool) {
	style, ok := badgeStyles[strings.ToLower(strings.TrimSpace(setID))]
	return style, ok
}

// BadgeGlyph returns the icon for a badge set, and whether one is defined.
// Unknown sets fall back to a neutral marker so an unrecognized badge still
// occupies its column rather than silently disappearing.
func BadgeGlyph(setID string) (string, bool) {
	style, ok := lookupBadgeStyle(setID)
	if !ok || style.glyph == "" {
		return unknownBadgeGlyph, false
	}
	return style.glyph, true
}

// badgeGlyphColor picks the theme color for a badge set. The glyph is text
// on the page, so it uses the kind's readable text color rather than the
// solid-badge fill. Unknown sets stay neutral, which keeps them legible
// without implying they carry any authority.
func badgeGlyphColor(setID string, tokens theme.Tokens) string {
	kind := theme.KindNeutral
	if style, ok := lookupBadgeStyle(setID); ok {
		kind = style.kind
	}
	return tokens.KindText(kind)
}

// badgeFragments renders a message's badges according to the active badge
// mode: bracketed text labels, single-cell glyphs, or nothing.
func badgeFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	mode := opts.badgeMode()
	if mode == display.BadgeModeOff || len(msg.Badges) == 0 {
		return nil
	}
	// Each glyph fragment reserves BadgeGlyphWidth (icon plus one trailing
	// pad cell), so callers supply any leading separator themselves rather
	// than getting a doubled space after an element that already ends in one.
	render := badgeGlyphFragment
	if mode != display.BadgeModeGlyph {
		render = badgeFallbackFragment
	}
	fragments := make([]Fragment, 0, len(msg.Badges))
	for _, badge := range msg.Badges {
		fragments = append(fragments, render(badge, opts))
	}
	return fragments
}

// badgeGlyphFragment renders one badge as a colored icon. The fixed
// BadgeGlyphWidth keeps badge columns aligned between rows even when a badge
// set has no glyph mapping and falls back to a neutral marker.
func badgeGlyphFragment(badge twitch.Badge, opts Options) Fragment {
	glyph, _ := BadgeGlyph(badge.SetID)
	return Fragment{
		Kind:       FragmentBadge,
		Text:       glyph,
		WidthCells: BadgeGlyphWidth,
		Style: FragmentStyle{
			Foreground: badgeGlyphColor(badge.SetID, opts.Tokens),
			Bold:       true,
		},
		Ref: badgeAssetRef(badge),
	}
}

func badgeLabel(badge twitch.Badge) string {
	return badgeName(badge.SetID, badge, func(string) bool { return true })
}

// badgeName brackets base as a badge label, or "badge" when base is empty.
// A badge version other than "1" is appended ("sub/12") when versionFits
// accepts the name it would follow.
func badgeName(base string, badge twitch.Badge, versionFits func(name string) bool) string {
	name := cmp.Or(base, "badge")
	if badge.ID != "" && badge.ID != "1" && versionFits(name) {
		name += "/" + badge.ID
	}
	return "[" + name + "]"
}

func badgeFallbackFragment(badge twitch.Badge, opts Options) Fragment {
	width := badgeFallbackWidth(badge, opts.Assets)
	text := badgeLabel(badge) + " "
	if opts.Assets.BadgeWidthCells > 0 {
		text = compactBadgeLabel(badge)
	}
	return Fragment{
		Kind:       FragmentBadge,
		Text:       text,
		WidthCells: width,
		Style:      opts.styles.badge,
		Ref:        badgeAssetRef(badge),
	}
}

// badgeSetWidth is the total width a message's badges will occupy under the
// active badge mode, used to budget the message prefix before rendering.
func badgeSetWidth(badges []twitch.Badge, opts Options) int {
	switch opts.badgeMode() {
	case display.BadgeModeOff:
		return 0
	case display.BadgeModeGlyph:
		return len(badges) * BadgeGlyphWidth
	default:
		width := 0
		for _, badge := range badges {
			width += badgeFallbackWidth(badge, opts.Assets)
		}
		return width
	}
}

func badgeFallbackWidth(badge twitch.Badge, assets AssetOptions) int {
	if assets.BadgeWidthCells > 0 {
		return assets.BadgeWidthCells
	}
	return termtext.Width(badgeLabel(badge) + " ")
}

// compactBadgeLabel names a badge in the few cells a fixed-width text badge
// gets. Sets with an accepted abbreviation in badgeStyles use it; anything else
// keeps its raw set ID, which termtext.FitEllipsis later truncates if it does
// not fit.
//
// A badge version other than "1" is appended ("sub/12" for a 12-month
// subscriber) when the name is short enough to leave room for it.
func compactBadgeLabel(badge twitch.Badge) string {
	name := badge.SetID
	if style, ok := lookupBadgeStyle(badge.SetID); ok && style.shortLabel != "" {
		name = style.shortLabel
	}
	return badgeName(name, badge, func(name string) bool { return termtext.Width(name) <= 3 })
}
