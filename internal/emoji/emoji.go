package emoji

import (
	"slices"
	"strconv"
)

const (
	emojiVariationText  = rune(0xFE0E)
	emojiVariationImage = rune(0xFE0F)
	emojiModifierMin    = rune(0x1F3FB)
	emojiModifierMax    = rune(0x1F3FF)
	emojiKeycap         = rune(0x20E3)
	emojiZWJ            = rune(0x200D)
)

// AssetID returns a provider-neutral ID for a standard emoji grapheme cluster.
// The ID is a lowercase hyphen-separated codepoint sequence with emoji
// presentation selectors removed.
func AssetID(cluster string) (string, bool) {
	// Most clusters seen in chat are plain ASCII text, which can never form
	// an emoji cluster; answer without allocating for them.
	if len(cluster) == 1 && cluster[0] < 0x80 && !isKeycapBase(rune(cluster[0])) {
		return "", false
	}
	runes := []rune(cluster)
	if !isStandardCluster(runes) {
		return "", false
	}

	// Build the ID in a stack buffer so the returned string is the only
	// allocation; formatting each codepoint and joining cost one per rune
	// more. 64 bytes holds a seven-codepoint ZWJ family; longer IDs grow.
	var buf [64]byte
	id := buf[:0]
	for _, r := range runes {
		if isVariationSelector(r) {
			continue
		}
		if len(id) > 0 {
			id = append(id, '-')
		}
		id = strconv.AppendUint(id, uint64(r), 16)
	}
	if len(id) == 0 {
		return "", false
	}
	return string(id), true
}

func isStandardCluster(runes []rune) bool {
	if len(runes) == 0 {
		return false
	}
	if isKeycapCluster(runes) {
		return true
	}
	if isRegionalIndicatorFlag(runes) {
		return true
	}
	// FE0E is the sender asking for text presentation.
	if slices.Contains(runes, emojiVariationText) {
		return false
	}
	if isLoneBase(runes) {
		return hasEmojiPresentation(runes)
	}

	seenBase := false
	expectBase := true
	afterModifier := false
	for _, r := range runes {
		switch {
		case isBase(r):
			if !expectBase {
				return false
			}
			seenBase = true
			expectBase = false
			afterModifier = false
		case isModifier(r):
			// A modifier applies to the base directly before it; two in a
			// row is not a real emoji sequence.
			if expectBase || !seenBase || afterModifier {
				return false
			}
			afterModifier = true
		case isVariationSelector(r):
		case r == emojiZWJ:
			if expectBase || !seenBase {
				return false
			}
			expectBase = true
		default:
			return false
		}
	}
	return seenBase && !expectBase
}

// isLoneBase reports whether runes is one base, optionally followed by FE0F.
func isLoneBase(runes []rune) bool {
	switch len(runes) {
	case 1:
		return isBase(runes[0])
	case 2:
		return isBase(runes[0]) && runes[1] == emojiVariationImage
	default:
		return false
	}
}

// hasEmojiPresentation reports whether a lone base renders as emoji: either
// the sender added FE0F, or the base defaults to emoji presentation.
// Text-default symbols (★, ©, bare ❤) stay text, and so do wide ones such
// as ☰ and 〰: cell width is not presentation.
func hasEmojiPresentation(runes []rune) bool {
	if runes[len(runes)-1] == emojiVariationImage {
		return true
	}
	return defaultsToEmoji(runes[0])
}

//go:generate go run gen_presentation.go

// defaultsToEmoji reports whether r has Emoji_Presentation=Yes in the
// Unicode emoji data, by binary search of the ranges in
// presentation_table.go.
func defaultsToEmoji(r rune) bool {
	lo, hi := 0, len(emojiPresentation)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch {
		case r < emojiPresentation[mid].lo:
			hi = mid
		case r > emojiPresentation[mid].hi:
			lo = mid + 1
		default:
			return true
		}
	}
	return false
}

func isKeycapCluster(runes []rune) bool {
	if len(runes) != 2 && len(runes) != 3 {
		return false
	}
	if !isKeycapBase(runes[0]) {
		return false
	}
	if len(runes) == 2 {
		return runes[1] == emojiKeycap
	}
	return runes[1] == emojiVariationImage && runes[2] == emojiKeycap
}

func isRegionalIndicatorFlag(runes []rune) bool {
	if len(runes) != 2 {
		return false
	}
	return isRegionalIndicator(runes[0]) && isRegionalIndicator(runes[1])
}

func isBase(r rune) bool {
	if isModifier(r) || isRegionalIndicator(r) {
		return false
	}
	switch {
	case r == 0x00A9 || r == 0x00AE || r == 0x203C || r == 0x2049 ||
		r == 0x2122 || r == 0x2139 || r == 0x2328 || r == 0x23CF ||
		r == 0x24C2 || r == 0x25B6 || r == 0x25C0 || r == 0x3030 ||
		r == 0x303D || r == 0x3297 || r == 0x3299:
		return true
	case r >= 0x2194 && r <= 0x2199:
		return true
	case r >= 0x21A9 && r <= 0x21AA:
		return true
	case r >= 0x231A && r <= 0x231B:
		return true
	case r >= 0x23E9 && r <= 0x23F3:
		return true
	case r >= 0x23F8 && r <= 0x23FA:
		return true
	case r >= 0x25AA && r <= 0x25AB:
		return true
	case r >= 0x25FB && r <= 0x25FE:
		return true
	case r >= 0x2600 && r <= 0x27BF:
		return true
	case r >= 0x2934 && r <= 0x2935:
		return true
	case r >= 0x2B05 && r <= 0x2B07:
		return true
	case r >= 0x2B1B && r <= 0x2B1C:
		return true
	case r == 0x2B50 || r == 0x2B55:
		return true
	case r >= 0x1F000 && r <= 0x1FAFF:
		return true
	default:
		return false
	}
}

func isKeycapBase(r rune) bool {
	return r == '#' || r == '*' || (r >= '0' && r <= '9')
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

func isModifier(r rune) bool {
	return r >= emojiModifierMin && r <= emojiModifierMax
}

func isVariationSelector(r rune) bool {
	return r == emojiVariationText || r == emojiVariationImage
}
