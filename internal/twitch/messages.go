package twitch

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// NormalizeIRCOAuthToken puts a token into the form Twitch IRC requires.
//
// Twitch's IRC login expects the access token prefixed with "oauth:", while
// every other place a token appears -- Helix headers, the OAuth endpoints,
// what a user pastes from the Twitch developer console -- uses it bare. The
// rule lives here because three packages need it and had a copy each: the
// config loader, the CLI, and the IRC transport writing the token to the wire
// after a refresh. Three copies of a rule about credentials is three chances
// for them to disagree about what gets sent.
//
// A blank token is returned unchanged: "oauth:" on its own is not a credential
// and would only turn a missing-token error into a rejected-login one.
func NormalizeIRCOAuthToken(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(strings.ToLower(value), "oauth:") {
		return value
	}
	return "oauth:" + value
}

// BareAccessToken strips the "oauth:" prefix (any case) an IRC-style token
// carries, since Helix and EventSub want the bare access token. It is the
// inverse of NormalizeIRCOAuthToken; both adapters share it so they cannot
// disagree about which token reaches the wire.
func BareAccessToken(value string) string {
	value = strings.TrimSpace(value)
	if prefix, body, ok := strings.Cut(value, ":"); ok && strings.EqualFold(prefix, "oauth") {
		return strings.TrimSpace(body)
	}
	return value
}

// IsMentionRune reports whether r can continue an "@name" mention in chat
// text: letters, digits and underscore, in any script.
//
// This is deliberately wider than a login. A channel login is ASCII
// [a-z0-9_] (ParseChannel), but mentions are found in what people type, so
// "@Zoë" stays one mention rather than ending at the "ë". Four packages need
// the predicate -- the IRC normalizer splitting mentions out of message text,
// the renderer doing the same for display, the message filter, and mention
// autocomplete -- so it lives with the rest of the model.
//
// Only the predicate is shared. The loops that use it genuinely differ: one
// stops at the first non-login rune, another strips a leading "@", another
// truncates. Sharing those would merge behaviors that are not the same.
func IsMentionRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// MaxChatMessageRunes is Twitch's per-message limit. Longer messages are
// rejected by the server, so twi truncates rather than sending something it
// knows will be dropped, and the composer counts down to it as you type.
const MaxChatMessageRunes = 500

// Provenance says how a chat payload reached twi: the transport delivery that
// carried it, and, for a shared-chat message, the channel and message it came
// from in the source room. It is shared by ChatMessage and UserNotice so the
// two cannot drift apart; the fields are promoted, so readers use
// message.DeliveryID as before.
type Provenance struct {
	// DeliveryID is the EventSub envelope's message ID, which history uses to
	// drop a redelivered notification. IRC leaves it blank.
	DeliveryID string
	// SourceChannelID and SourceChannelLogin name the channel a shared-chat
	// payload originated in; both are blank for ordinary chat.
	SourceChannelID    string
	SourceChannelLogin string
	// SourceMessageID is the payload's message ID in the source channel.
	SourceMessageID string
	// SourceBadges are the author's badges in the source channel.
	SourceBadges []Badge
}

type ChatMessage struct {
	// PlatformMessageType retains Twitch documented message categories without changing UI kinds.
	PlatformMessageType string
	Provenance
	ID          string
	Channel     string
	ChannelID   string
	Timestamp   time.Time
	AuthorLogin string
	AuthorID    string
	DisplayName string
	AuthorColor string
	AvatarURL   string
	Badges      []Badge
	Text        string
	Fragments   []MessageFragment
	Emotes      []Emote
	Reply       *Reply
	Type        MessageType
	Deleted     bool
	// Bits is the cheer amount from a Twitch PRIVMSG's "bits" tag, or 0 for a
	// message with no cheer. Cheers arrive as ordinary chat messages (not a
	// USERNOTICE), so this is the only signal that a message is a cheer.
	Bits int
	// FirstMessage marks a chatter's very first message in this channel,
	// from Twitch's "first-msg" tag. Twitch computes it server-side, so it
	// is accurate across devices and sessions in a way twi's own roster
	// cannot be.
	FirstMessage bool
	// SystemEventID identifies a normalized non-chat event associated with a
	// notice/system row, such as "raid" from a Twitch USERNOTICE msg-id.
	SystemEventID string
	// RawTags is retained only for diagnostics/debug views. UI and renderer
	// behavior should use normalized fields above instead of transport tags.
	RawTags map[string]string
}

// AuthorKey is the stable identity of the author: the first non-blank of
// login, user ID and display name, trimmed, or "" when the message names
// nobody. Compare keys with strings.EqualFold, the one rule chat grouping
// uses; the case is kept so comparing never allocates.
func (m ChatMessage) AuthorKey() string {
	for _, identity := range []string{m.AuthorLogin, m.AuthorID, m.DisplayName} {
		if identity = strings.TrimSpace(identity); identity != "" {
			return identity
		}
	}
	return ""
}

// AuthorLabel is the name to show for the author: the display name, else the
// login, trimmed, or "" when the message has neither. Callers pick their own
// fallback for "".
func (m ChatMessage) AuthorLabel() string {
	if name := strings.TrimSpace(m.DisplayName); name != "" {
		return name
	}
	return strings.TrimSpace(m.AuthorLogin)
}

// HasAuthor reports whether a user wrote the message: it is not a notice or
// system row, and AuthorKey names someone.
func (m ChatMessage) HasAuthor() bool {
	switch m.Type {
	case MessageTypeNotice, MessageTypeSystem:
		return false
	}
	return m.AuthorKey() != ""
}

type MessageType string

const (
	MessageTypeChat   MessageType = "chat"
	MessageTypeAction MessageType = "action"
	MessageTypeNotice MessageType = "notice"
	MessageTypeSystem MessageType = "system"
)

type MessageFragment struct {
	Bits int
	Tier int
	Type FragmentType
	Text string
	Ref  AssetRef
}

type FragmentType string

const (
	FragmentText    FragmentType = "text"
	FragmentMention FragmentType = "mention"
	FragmentEmote   FragmentType = "emote"
	FragmentEmoji   FragmentType = "emoji"
	FragmentBits    FragmentType = "bits"
	FragmentGIF     FragmentType = "gif"
)

type Badge struct {
	SetID string
	ID    string
	Info  string
	Ref   AssetRef
}

type Emote struct {
	ID    string
	Name  string
	Start int
	End   int
	Ref   AssetRef
}

type Reply struct {
	ParentMessageID string
	ParentAuthorID  string
	ParentLogin     string
	ParentAuthor    string
	ParentText      string
}

type AssetRef struct {
	Kind AssetKind
	ID   string
	URL  string
}

// AssetKind names what an AssetRef points at. Every adapter and the renderer
// use these values, so the same asset gets the same ref whichever transport
// delivered it.
type AssetKind string

const (
	AssetKindTwitchEmote AssetKind = "twitch_emote"
	AssetKindBadge       AssetKind = "badge"
	AssetKindAvatar      AssetKind = "avatar"
	AssetKindEmoji       AssetKind = "emoji"
	AssetKindUser        AssetKind = "user"
	AssetKindCheermote   AssetKind = "cheermote"
	AssetKindGIF         AssetKind = "gif"
)

const twitchEmoteStaticURLTemplate = "https://static-cdn.jtvnw.net/emoticons/v2/%s/static/light/2.0"

// EmoteAssetRef is the ref for the Twitch emote with this ID: its static CDN
// image URL, or no URL when the ID is blank.
func EmoteAssetRef(id string) AssetRef {
	id = strings.TrimSpace(id)
	ref := AssetRef{Kind: AssetKindTwitchEmote, ID: id}
	if id != "" {
		ref.URL = fmt.Sprintf(twitchEmoteStaticURLTemplate, id)
	}
	return ref
}

func StaticEmoteCDNURL(raw string) (cleanURL, id string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil {
		return "", "", false
	}
	if strings.ToLower(parsed.Scheme) != "https" || strings.ToLower(parsed.Hostname()) != "static-cdn.jtvnw.net" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	if len(parts) < 3 || parts[0] != "emoticons" || parts[1] != "v2" {
		return "", "", false
	}
	unescapedID, err := url.PathUnescape(parts[2])
	if err != nil {
		return "", "", false
	}
	id = strings.TrimSpace(unescapedID)
	if id == "" || strings.ContainsAny(id, `/\`) {
		return "", "", false
	}
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String(), id, true
}
