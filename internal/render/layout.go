package render

import (
	"strings"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

// RendersTimestamp reports whether settings can draw a message timestamp.
func (s Settings) RendersTimestamp() bool {
	switch display.NormalizeLayoutMode(string(s.Layout)) {
	case display.LayoutCompact:
		return false
	case display.LayoutGrouped:
		return s.Width >= groupedMinWidthForTimestamp
	default:
		return s.Width >= inlineMinWidthForTimestamp
	}
}

// RendersAuthorMeta reports whether settings can draw clock-dependent author
// metadata on group headers.
func (s Settings) RendersAuthorMeta() bool {
	return display.NormalizeLayoutMode(string(s.Layout)) == display.LayoutGrouped && s.Width >= groupedMinWidthForAuthorMeta
}

// groupedRows renders display.LayoutGrouped: an author header row followed
// by the message text indented beneath it. Consecutive messages from the same
// author (Options.ContinuesGroup) skip the header, so a run of messages reads
// as one block under a single name.
func groupedRows(msg twitch.ChatMessage, opts Options, cells []clusterCell) []Row {
	indent := groupedIndentWidth(opts.Width)
	var rows []Row
	if !opts.ContinuesGroup {
		header := groupedHeaderFragments(msg, opts)
		headerRows := rowBuilder{
			width:       opts.Width,
			indentWidth: indent,
			current:     Row{Fragments: make([]Fragment, 0, len(header))},
			contCap:     4,
		}
		headerRows.allocateScratch(header, nil)
		headerRows.placeHeader(header)
		rows = append(headerRows.rows, headerRows.current)
	}

	content := messageContent(msg, opts, cells)
	indentFragment := []Fragment{{Kind: FragmentText, Text: strings.Repeat(" ", indent)}}
	contCap := rowFragmentCap(len(content), opts.Width)
	body := rowBuilder{
		width:   opts.Width,
		current: Row{Fragments: make([]Fragment, 0, contCap)},
		contCap: contCap,
	}
	body.allocateScratch(indentFragment, content)
	body.place(indentFragment)
	body.used, body.indentWidth = indent, indent
	body.placeSegmented(content)
	// A message with no body leaves current holding only indent padding;
	// emitting it would draw a stray blank row in chat.
	if rowHasContent(body.current) {
		body.rows = append(body.rows, body.current)
	}
	rows = append(rows, body.rows...)
	return rows
}

// groupedIndentWidth is how far grouped message text is inset under its
// author header. It scales down on narrow terminals so the indent never eats
// the message.
func groupedIndentWidth(width int) int {
	switch {
	case width >= 40:
		return 3
	case width >= 20:
		return 2
	default:
		return 0
	}
}

// Responsive breakpoints: the narrowest terminal width at which each optional
// decoration is still drawn. Below a decoration's breakpoint it is dropped so
// the message text keeps its room.
//
// The two layouts drop things in different orders because they spend their
// horizontal space differently, so each keeps its own ladder:
//
//   - Inline (chooseDecorations) puts everything on the message row, so the
//     widest and least essential goes first: badges, then the avatar, then the
//     timestamp. The first-message mark shares the avatar's breakpoint.
//   - Grouped (groupedHeaderFragments) gives the author their own row, which
//     leaves more room for identity and less need for the clock: author
//     metadata goes first, then the timestamp, then the avatar, and badges are
//     kept the longest.
//
// The numbers are paired, not shared: making both layouts drop a decoration at
// the same width would change what is rendered.
const (
	inlineMinWidthForTimestamp    = 16
	inlineMinWidthForAvatar       = 24
	inlineMinWidthForFirstMessage = 24
	inlineMinWidthForBadges       = 28

	groupedMinWidthForBadges     = 24
	groupedMinWidthForAvatar     = 28
	groupedMinWidthForTimestamp  = 30
	groupedMinWidthForAuthorMeta = 46
)

// groupedHeaderFragments builds the author row for display.LayoutGrouped:
// avatar chip, username, badges, then muted metadata (timestamp and author
// context), as "[ND] nova_dev ⚔ ★  20:15 · mod · seen 8m".
// The username carries the heading weight here - a terminal cannot vary font
// size, so the visual hierarchy between "who" and "what" comes from putting
// the name on its own bold, colored row above unemphasized body text.
func groupedHeaderFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	author := displayAuthor(msg)
	color := usernameColor(msg, opts.Palette)
	fragments := make([]Fragment, 0, 4+len(msg.Badges))
	if opts.Assets.ShowAvatars && opts.Width >= groupedMinWidthForAvatar {
		fragments = append(fragments, avatarFallbackFragment(msg, opts, author, color))
	}
	fragments = append(fragments, usernameFragment(msg, opts, color))
	if headerDrawsBadges(&msg, &opts) {
		fragments = append(fragments, Fragment{Kind: FragmentText, Text: " "})
		fragments = append(fragments, badgeFragments(msg, opts)...)
	}
	return appendHeaderClock(fragments, msg, opts)
}

// headerDrawsBadges reports whether a grouped header draws msg's badges.
func headerDrawsBadges(msg *twitch.ChatMessage, opts *Options) bool {
	return len(msg.Badges) > 0 && opts.badgeMode() != display.BadgeModeOff && opts.Width >= groupedMinWidthForBadges
}

// headerClockGap is the space before a grouped header's clock: two cells
// after the name, one after the badges, since a badge already reserves the
// cell after it.
func headerClockGap(msg *twitch.ChatMessage, opts *Options) string {
	if headerDrawsBadges(msg, opts) {
		return " "
	}
	return "  "
}

// appendHeaderClock appends the end of a grouped header that moves with the
// clock: the timestamp and the author meta, each where the width has room
// for it. Retime draws it again on its own.
func appendHeaderClock(fragments []Fragment, msg twitch.ChatMessage, opts Options) []Fragment {
	if opts.Width >= groupedMinWidthForTimestamp {
		label := stampLabelOf(msg.Timestamp, opts.Meta.Now)
		var buf [16]byte
		fragments = append(fragments, Fragment{
			Kind:  FragmentTimestamp,
			Text:  string(label.appendTo(append(buf[:0], headerClockGap(&msg, &opts)...))),
			Style: opts.styles.timestamp,
		})
	}
	if text := authorMetaText(opts.Meta); text != "" && opts.Width >= groupedMinWidthForAuthorMeta {
		fragments = append(fragments, Fragment{Kind: FragmentText, Text: text, Style: opts.styles.meta})
	}
	return fragments
}
