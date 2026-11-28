package render

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// AuthorMeta is per-user context the renderer cannot derive from a message on
// its own. It is resolved by the app from its channel roster (badges seen so
// far, membership, polled follower data) and handed in per message.
//
// Every field is optional: a zero AuthorMeta renders no metadata rather than
// claiming a user has no roles or does not follow.
type AuthorMeta struct {
	// Role is the highest-precedence role label ("mod", "vip", ...) or "".
	Role string
	// SubscribedMonths is subscriber tenure in months, or 0 when unknown.
	SubscribedMonths int
	// FollowsSince is when the author followed the channel. It is only
	// meaningful when FollowKnown is set; twi usually has follower data for
	// just the most recent page of followers.
	FollowsSince time.Time
	FollowKnown  bool
	// FirstSeen is when twi first saw this author in this session. It is not
	// when they joined the channel - that is not knowable from IRC.
	FirstSeen time.Time
	// Now anchors relative durations. Zero means "use wall clock", which
	// tests override for determinism.
	Now time.Time
}

func (a AuthorMeta) empty() bool {
	return a.Role == "" && a.SubscribedMonths == 0 && !a.FollowKnown && a.FirstSeen.IsZero()
}

func (a AuthorMeta) now() time.Time {
	if a.Now.IsZero() {
		return time.Now()
	}
	return a.Now
}

// usernameFragment renders the author name in their stable identity color.
//
// FullUsername appends the login when the display name is not simply a
// recapitalization of it - Twitch allows CJK and stylized display names that
// are otherwise impossible to tie back to an account you can mention.
func usernameFragment(msg twitch.ChatMessage, opts Options) Fragment {
	return usernameFragmentWithColor(msg, opts, usernameColor(msg, opts.Palette))
}

// usernameFragmentWithColor renders the author name using an already-computed
// identity color. It lets callers that also need the color for something else
// (messagePrefix's avatar chip) compute it once and share it instead of each
// fragment hashing the identity independently.
func usernameFragmentWithColor(msg twitch.ChatMessage, opts Options, color string) Fragment {
	author := displayAuthor(msg)
	if opts.FullUsername {
		login := strings.TrimSpace(msg.AuthorLogin)
		if login != "" && !strings.EqualFold(login, author) {
			author += " (" + login + ")"
		}
	}
	return Fragment{
		Kind: FragmentUsername,
		Text: author,
		Style: FragmentStyle{
			Foreground: color,
			Bold:       true,
		},
	}
}

// authorMetaFragments renders the muted author context: role, subscriber
// tenure, whether they follow the channel, and how long twi has seen them.
//
// Anything twi does not actually know is omitted rather than guessed, so an
// absent "follows" note means "no follower data", never "does not follow".
func authorMetaFragments(opts Options) []Fragment {
	meta := opts.Meta
	if meta.empty() {
		return nil
	}
	parts := make([]string, 0, 4)
	if meta.Role != "" {
		parts = append(parts, meta.Role)
	}
	if meta.SubscribedMonths > 0 {
		parts = append(parts, fmt.Sprintf("sub %dmo", meta.SubscribedMonths))
	}
	if meta.FollowKnown {
		if meta.FollowsSince.IsZero() {
			parts = append(parts, "follows")
		} else {
			parts = append(parts, "follows "+humanizeDuration(meta.now().Sub(meta.FollowsSince)))
		}
	}
	if !meta.FirstSeen.IsZero() {
		parts = append(parts, "seen "+humanizeDuration(meta.now().Sub(meta.FirstSeen)))
	}
	if len(parts) == 0 {
		return nil
	}
	return []Fragment{{
		Kind: FragmentText,
		Text: " · " + strings.Join(parts, " · "),
		Style: FragmentStyle{
			Foreground: opts.Palette.Muted,
			Italic:     true,
		},
	}}
}

func usernameColor(msg twitch.ChatMessage, palette theme.Palette) string {
	identity := msg.AuthorLogin
	if identity == "" {
		identity = msg.DisplayName
	}
	if identity == "" {
		identity = msg.AuthorID
	}
	return theme.IdentityColor(identity, []string{palette.Background, palette.Surface}, palette.Foreground)
}

func displayAuthor(msg twitch.ChatMessage) string {
	if msg.DisplayName != "" {
		return msg.DisplayName
	}
	if msg.AuthorLogin != "" {
		return msg.AuthorLogin
	}
	if msg.Type == twitch.MessageTypeNotice {
		return "notice"
	}
	if msg.Type == twitch.MessageTypeSystem {
		return "system"
	}
	return "unknown"
}

func avatarFallbackFragment(msg twitch.ChatMessage, opts Options, author string) Fragment {
	return avatarFallbackFragmentWithColor(msg, opts, author, usernameColor(msg, opts.Palette))
}

// avatarFallbackFragmentWithColor renders the avatar chip using an
// already-computed identity color. See usernameFragmentWithColor.
func avatarFallbackFragmentWithColor(msg twitch.ChatMessage, opts Options, author string, color string) Fragment {
	ref := twitch.AssetRef{
		Kind: "avatar",
		ID:   msg.AuthorID,
		URL:  msg.AvatarURL,
	}
	if ref.ID == "" {
		ref.ID = msg.AuthorLogin
	}
	if ref.ID == "" {
		ref.ID = author
	}
	return Fragment{
		Kind:       FragmentAvatar,
		Text:       avatarFallbackText(msg, author),
		WidthCells: opts.Assets.AvatarWidthCells,
		Style: FragmentStyle{
			Foreground: opts.Palette.Background,
			Background: color,
			Bold:       true,
		},
		Ref: ref,
	}
}

func avatarFallbackText(msg twitch.ChatMessage, author string) string {
	source := author
	if source == "" {
		source = displayAuthor(msg)
	}
	initials := initials(source)
	if initials == "" {
		initials = "?"
	}
	return "[" + initials + "]"
}

func initials(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	words := strings.FieldsFunc(value, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || unicode.IsSpace(r)
	})
	if len(words) == 0 {
		words = []string{value}
	}
	var builder strings.Builder
	for _, word := range words {
		if clusters := graphemeStrings(word); len(clusters) > 0 {
			builder.WriteString(strings.ToUpper(clusters[0]))
		}
		if textWidth(builder.String()) >= 2 {
			break
		}
	}
	return takeCells(builder.String(), 2)
}
