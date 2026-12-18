package render

import (
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// AuthorKey is the author context Rows draws for a message, minus the raw
// clock: its TimeKey stands for the drawn timestamp and ages, so a minute
// passing keeps the key while that text is unchanged. A row cache compares
// keys instead of AuthorMeta. A key is comparable and building one does not
// allocate.
type AuthorKey struct {
	role             string
	subscribedMonths int
	followKnown      bool
	time             TimeKey
}

// AuthorKeyOf keys msg on the author text Rows draws for it under opts. Only
// a grouped header wide enough for author meta draws the roster context.
// Every other row keys on its timestamp alone, so a "seen" age ticking over
// cannot make a row miss that never shows it.
func AuthorKeyOf(msg twitch.ChatMessage, opts Options) AuthorKey {
	return authorKeyOf(&msg, &opts)
}

func authorKeyOf(msg *twitch.ChatMessage, opts *Options) AuthorKey {
	if !opts.RendersAuthorMeta() || opts.ContinuesGroup {
		return AuthorKey{time: timeKeyOf(msg.Timestamp, &AuthorMeta{Now: opts.Meta.Now})}
	}
	meta := &opts.Meta
	return AuthorKey{meta.Role, meta.SubscribedMonths, meta.FollowKnown, timeKeyOf(msg.Timestamp, meta)}
}

// sameAuthor reports whether k and other draw the same author context but
// for the clock.
func (k AuthorKey) sameAuthor(other AuthorKey) bool {
	return k.role == other.role && k.subscribedMonths == other.subscribedMonths && k.followKnown == other.followKnown
}

// KeepsRowCount reports whether the rows Rows drew for msg under the author
// key was keep their count under opts, which has the same Settings and
// group position. Only a grouped header draws the clock at its own width:
// the inline clock reserves a fixed width, and compact rows and grouped
// continuations draw none. A header keeps its count when every clock label
// keeps its width, since each label is one word and the header breaks at
// the same places, or when the header fits on one row with either key's
// labels. It allocates nothing, and it takes pointers because a minute
// boundary asks it about every header in the backlog.
func KeepsRowCount(msg *twitch.ChatMessage, opts *Options, was AuthorKey) bool {
	if opts.layout() != display.LayoutGrouped || opts.ContinuesGroup {
		return true
	}
	// As authorKeyOf draws it: a grouped header too narrow for author meta
	// keys on its timestamp alone.
	meta := &opts.Meta
	if opts.Width < groupedMinWidthForAuthorMeta {
		meta = &AuthorMeta{Now: meta.Now}
	} else if !was.sameAuthor(AuthorKey{role: meta.Role, subscribedMonths: meta.SubscribedMonths, followKnown: meta.FollowKnown}) {
		return false
	}
	if was.time.sameWidthsAt(msg.Timestamp, meta) {
		return true
	}
	measured := opts.measured()
	return headerFitsBoth(msg, &measured, was.time, timeKeyOf(msg.Timestamp, meta))
}

// Retime is Rows for a grouped header whose clock text is all that changed:
// rows were drawn for msg under the author key was, with opts' Settings and
// group position. When the header fits on one row with both keys' labels,
// only its timestamp and author meta are drawn again, and the other rows
// are rows' own. ok is false when Rows has to run instead.
func Retime(rows []Row, msg twitch.ChatMessage, opts Options, was AuthorKey) (retimed []Row, ok bool) {
	opts = opts.normalized()
	now := authorKeyOf(&msg, &opts)
	if len(rows) == 0 || opts.layout() != display.LayoutGrouped || opts.ContinuesGroup ||
		!was.sameAuthor(now) || !headerFitsBoth(&msg, &opts, was.time, now.time) {
		return nil, false
	}
	header := rows[0].Fragments
	clock := slices.IndexFunc(header, func(f Fragment) bool { return f.Kind == FragmentTimestamp })
	if clock < 0 {
		return nil, false
	}
	retimed = slices.Clone(rows)
	retimed[0] = Row{Fragments: appendHeaderClock(header[:clock:clock], msg, opts)}
	return retimed, true
}

// headerFitsBoth reports whether msg's grouped header fits on one row under
// measured opts with the clock labels of a and of b. A header that fits
// never wraps, so it is one row with either.
func headerFitsBoth(msg *twitch.ChatMessage, opts *Options, a, b TimeKey) bool {
	return headerCells(msg, opts, a) <= opts.Width && headerCells(msg, opts, b) <= opts.Width
}

// headerCells is the width of the header groupedHeaderFragments draws for
// msg under measured opts, with the clock labels of key, counted without
// drawing it. A name with a line break, which the wrapper breaks the row
// at, measures wider than any row.
func headerCells(msg *twitch.ChatMessage, opts *Options, key TimeKey) int {
	author := displayAuthor(*msg)
	if login := strings.TrimSpace(msg.AuthorLogin); opts.FullUsername && login != "" && !strings.EqualFold(login, author) {
		author += " (" + login + ")"
	}
	if strings.Contains(author, "\n") {
		return opts.Width + 1
	}
	cells := termtext.Width(author)
	if opts.Assets.ShowAvatars && opts.Width >= groupedMinWidthForAvatar {
		cells += opts.Assets.AvatarWidthCells
	}
	if headerDrawsBadges(msg, opts) {
		cells += 1 + badgeSetWidth(msg.Badges, *opts)
	}
	if opts.Width >= groupedMinWidthForTimestamp {
		cells += len(headerClockGap(msg, opts)) + key.stamp.width()
	}
	if opts.Width >= groupedMinWidthForAuthorMeta {
		cells += authorMetaCells(opts.Meta, key)
	}
	return cells
}

// metaSeparatorCells is the width of metaSeparator.
var metaSeparatorCells = termtext.Width(metaSeparator)

// authorMetaCells is the width of authorMetaText for meta, with the ages of
// key in place of meta's own.
func authorMetaCells(meta AuthorMeta, key TimeKey) int {
	if meta.empty() {
		return 0
	}
	cells := 0
	if meta.Role != "" {
		cells += metaSeparatorCells + termtext.Width(meta.Role)
	}
	if meta.SubscribedMonths > 0 {
		cells += metaSeparatorCells + len("sub mo") + decimalWidth(meta.SubscribedMonths)
	}
	if meta.FollowKnown {
		cells += metaSeparatorCells + len("follows")
		if key.follow.unit != 0 {
			cells += 1 + key.follow.width()
		}
	}
	if key.seen.unit != 0 {
		cells += metaSeparatorCells + len("seen ") + key.seen.width()
	}
	return cells
}
