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
			Info:  textsafe.Display(info[key]),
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

func parseBadges(raw string, info map[string]string) []twitch.Badge {
	if raw == "" {
		return nil
	}

	var badges []twitch.Badge
	for _, rawBadge := range strings.Split(raw, ",") {
		setID, id, ok := strings.Cut(rawBadge, "/")
		if !ok || setID == "" {
			continue
		}
		badges = append(badges, twitch.Badge{
			SetID: textsafe.Display(setID),
			ID:    textsafe.Display(id),
			Info:  textsafe.Display(info[setID]),
		})
	}
	return badges
}

func parseBadgeInfo(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	info := make(map[string]string)
	for _, badge := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(badge, "/")
		if !ok || key == "" {
			continue
		}
		info[key] = value
	}
	return info
}
