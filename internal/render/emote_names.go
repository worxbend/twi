package render

import (
	"strings"
	"unicode"

	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/twitch"
)

// EmoteNames is the set of emote names a channel can use, so Rows can draw
// a word typed as plain text as the emote it names. Twitch tags the emotes it
// recognizes with ranges or fragments, and those are drawn as emotes
// already; this covers text the message carries no emote data for, such as
// the mock feed. A set is immutable once built, so Settings can compare two
// by pointer: a new set is a new pointer, which drops the rows rendered
// without it.
type EmoteNames struct {
	refs map[string]twitch.AssetRef
}

// NewEmoteNames builds the set from emote names and their asset references.
// Names are matched case-sensitively, as Twitch matches them. An empty name,
// a name with a space in it, and an emoji (which Rows draws as an emoji) are
// left out. It returns nil when no name is left.
func NewEmoteNames(refs map[string]twitch.AssetRef) *EmoteNames {
	kept := make(map[string]twitch.AssetRef, len(refs))
	for name, ref := range refs {
		if name == "" || strings.ContainsFunc(name, unicode.IsSpace) {
			continue
		}
		if _, isEmoji := emoji.AssetID(name); isEmoji {
			continue
		}
		kept[name] = withEmoteDefaults(ref, "")
	}
	if len(kept) == 0 {
		return nil
	}
	return &EmoteNames{refs: kept}
}

// lookup reports the asset reference of the emote named word. A nil set
// knows no names.
func (e *EmoteNames) lookup(word string) (twitch.AssetRef, bool) {
	if e == nil {
		return twitch.AssetRef{}, false
	}
	ref, ok := e.refs[word]
	return ref, ok
}
