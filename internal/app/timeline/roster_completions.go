package timeline

import (
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

type rankedChatter struct {
	chatter *Chatter
	tier    int
}

// Completions returns logins matching prefix for @mention autocomplete,
// ranked by how recently each chatter was seen so the people currently
// talking come first. An empty prefix lists everyone, most recent first.
//
// The strip shows at most limit names, so the scan keeps that many. Sorting
// every match was a large part of a composer frame on a full roster.
func (r *Roster) Completions(prefix string, limit int) []*Chatter {
	prefix = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(prefix, "@")))
	return r.CompletionsByRank(limit, func(entry *Chatter) int {
		if completionMatches(entry, prefix) {
			return 1
		}
		return 0
	})
}

// CompletionsByRank returns up to limit chatters for which rank returns > 0,
// ordered by higher rank tier first, then most recently seen, then login
// ascending.
func (r *Roster) CompletionsByRank(limit int, rank func(*Chatter) int) []*Chatter {
	if r == nil || limit <= 0 || rank == nil {
		return nil
	}
	ranked := make([]rankedChatter, 0, limit)
	for _, entry := range r.entries {
		tier := rank(entry)
		if tier <= 0 {
			continue
		}
		ranked = insertRankedChatter(ranked, rankedChatter{chatter: entry, tier: tier}, limit)
	}
	if len(ranked) == 0 {
		return nil
	}
	out := make([]*Chatter, len(ranked))
	for i, item := range ranked {
		out[i] = item.chatter
	}
	return out
}

func completionMatches(entry *Chatter, prefix string) bool {
	if prefix == "" {
		return true
	}
	if strings.HasPrefix(entry.Login, prefix) {
		return true
	}
	return strings.HasPrefix(entry.displayNameLower, prefix)
}

// insertRankedChatter puts item into ranked, ordered by tier descending, then
// newest first, then login ascending, dropping the tail past limit.
func insertRankedChatter(ranked []rankedChatter, item rankedChatter, limit int) []rankedChatter {
	if len(ranked) == limit && !rankedChatterBefore(item, ranked[limit-1]) {
		return ranked
	}
	index := len(ranked)
	for i, current := range ranked {
		if rankedChatterBefore(item, current) {
			index = i
			break
		}
	}
	if len(ranked) < limit {
		ranked = append(ranked, rankedChatter{})
	}
	copy(ranked[index+1:], ranked[index:len(ranked)-1])
	ranked[index] = item
	return ranked
}

func rankedChatterBefore(left, right rankedChatter) bool {
	if left.tier != right.tier {
		return left.tier > right.tier
	}
	return completionRanksBefore(left.chatter, right.chatter)
}

func completionRanksBefore(left, right *Chatter) bool {
	if !left.LastSeen.Equal(right.LastSeen) {
		return left.LastSeen.After(right.LastSeen)
	}
	return left.Login < right.Login
}

// Name returns the best display form for a chatter: the Twitch display name
// when known, otherwise the login.
func (e *Chatter) Name() string {
	if e == nil {
		return ""
	}
	if name := strings.TrimSpace(e.DisplayName); name != "" {
		return name
	}
	return e.Login
}

// MentionName is what a completed @mention inserts. Twitch matches mentions
// by login, so the display name is used only when it is the login recased:
// a localized one (田中 for tanaka) would notify no one.
func (e *Chatter) MentionName() string {
	if name := e.Name(); strings.EqualFold(name, e.Login) {
		return name
	}
	return e.Login
}

// RoleLabel returns the short label of a chatter's highest role, or "" when
// they hold none. Precedence is twitch.Role's, Twitch's own badge ordering.
func (e *Chatter) RoleLabel() string {
	if e == nil {
		return ""
	}
	switch e.Roles.Highest() {
	case twitch.RoleBroadcaster:
		return "broadcaster"
	case twitch.RoleStaff:
		return "staff"
	case twitch.RoleModerator:
		return "mod"
	case twitch.RoleVIP:
		return "vip"
	case twitch.RoleSubscriber:
		return "sub"
	default:
		return ""
	}
}
