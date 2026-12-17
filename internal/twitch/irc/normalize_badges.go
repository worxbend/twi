package irc

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

func normalizeBadges(in map[string]int, tags map[string]string) []twitch.Badge {
	info := parseBadgeInfo(tags["badge-info"])
	if rawBadges := tags["badges"]; rawBadges != "" {
		return parseBadges(rawBadges, info)
	}
	if len(in) == 0 {
		return nil
	}

	badges := make([]twitch.Badge, 0, len(in))
	for _, key := range slices.Sorted(maps.Keys(in)) {
		badges = append(badges, twitch.Badge{
			SetID: textsafe.Display(key),
			ID:    strconv.Itoa(in[key]),
			Info:  textsafe.Display(info.lookup(key)),
		})
	}
	return badges
}

func userLogin(user gempir.User, tags map[string]string) string {
	if tags["login"] != "" {
		return textsafe.Display(tags["login"])
	}
	return textsafe.Display(user.Name)
}

func parseBadges(raw string, info badgeInfo) []twitch.Badge {
	if raw == "" {
		return nil
	}

	badges := make([]twitch.Badge, 0, strings.Count(raw, ",")+1)
	for rawBadge := range strings.SplitSeq(raw, ",") {
		setID, id, ok := strings.Cut(rawBadge, "/")
		if !ok || setID == "" {
			continue
		}
		badges = append(badges, twitch.Badge{
			SetID: textsafe.Display(setID),
			ID:    textsafe.Display(id),
			Info:  textsafe.Display(info.lookup(setID)),
		})
	}
	if len(badges) == 0 {
		return nil
	}
	return badges
}

// badgeInfo is a parsed badge-info tag: badge set ID to its info value, such
// as subscriber tenure. Twitch nearly always sends one entry, which is kept
// in key and value; a map is built only for a second distinct entry.
type badgeInfo struct {
	key, value string
	many       map[string]string
}

func (b badgeInfo) lookup(setID string) string {
	if b.many != nil {
		return b.many[setID]
	}
	if setID != "" && setID == b.key {
		return b.value
	}
	return ""
}

func parseBadgeInfo(raw string) badgeInfo {
	var info badgeInfo
	for badge := range strings.SplitSeq(raw, ",") {
		key, value, ok := strings.Cut(badge, "/")
		switch {
		case !ok || key == "":
		case info.many != nil:
			info.many[key] = value
		case info.key == "" || info.key == key:
			info.key, info.value = key, value
		default:
			info.many = map[string]string{info.key: info.value, key: value}
		}
	}
	return info
}
