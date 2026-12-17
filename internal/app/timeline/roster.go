package timeline

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

var _ SelfRoster = (*Roster)(nil)

const (
	// rosterMaxEntries bounds per-channel memory. Large channels can cycle
	// through far more logins than anyone will ever mention or inspect, so
	// the least recently seen entries are evicted past this point.
	rosterMaxEntries = 4096

	// rosterEvictionSlack amortizes eviction: evictOldest only sorts and
	// prunes once the roster has grown this far past the cap, so each pass
	// removes a batch instead of running on every new unique chatter.
	rosterEvictionSlack = 64

	// rosterActiveWindow is how long a chatter counts as "active" after their
	// last message when Twitch is not sending membership for the channel.
	rosterActiveWindow = 10 * time.Minute
)

// Roster is a best-effort per-channel view of who is in chat and what
// twi knows about them.
//
// Two independent signals feed it, and neither is complete on its own:
// membership JOIN/PART (accurate presence, but Twitch batches it, delays it,
// and stops sending it entirely for large channels) and chat messages
// (authoritative identity and badges, but only for people who actually
// speak). Presence therefore falls back to a recency window when membership
// is silent - see ActiveCount.
type Roster struct {
	entries map[string]*Chatter
	// membershipSeen records whether Twitch has ever sent membership for this
	// channel. Until it has, presence is inferred from message recency alone.
	membershipSeen bool
	presentCount   int
}

// Chatter is everything twi knows about one chatter in one channel.
type Chatter struct {
	Login       string
	DisplayName string
	Color       string
	// displayNameLower is DisplayName lowercased when observeAuthor set it,
	// so completion matching does not lowercase every chatter per keystroke.
	displayNameLower string

	// Present is JOIN/PART state. It is only meaningful once the roster has
	// seen any membership traffic at all (see Roster.membershipSeen).
	Present bool
	// FirstSeen is when twi first observed this chatter in this session, not
	// when they first appeared in the channel - twi has no way to know that.
	FirstSeen time.Time
	LastSeen  time.Time
	Messages  int

	// Roles holds every role the chatter's badges have granted this session.
	Roles twitch.Role
	// SubscribedMonths is the cumulative tenure Twitch reports in the
	// subscriber badge's badge-info tag, or 0 when unknown.
	SubscribedMonths int

	// FollowsSince is set only for chatters twi has seen in a Get Channel
	// Followers page. FollowKnown distinguishes "confirmed follower" from
	// "twi has no follower data for this user", which is the common case:
	// twi only polls the most recent page of followers.
	FollowsSince time.Time
	FollowKnown  bool
}

// NewRoster returns an empty roster.
func NewRoster() *Roster {
	return &Roster{entries: make(map[string]*Chatter)}
}

func (r *Roster) ensure(login string, at time.Time) *Chatter {
	key := strings.ToLower(strings.TrimSpace(login))
	if r == nil || key == "" {
		return nil
	}
	if r.entries == nil {
		r.entries = make(map[string]*Chatter)
	}
	entry, ok := r.entries[key]
	if !ok {
		entry = &Chatter{Login: key, FirstSeen: at}
		r.entries[key] = entry
	}
	if entry.FirstSeen.IsZero() || (!at.IsZero() && at.Before(entry.FirstSeen)) {
		entry.FirstSeen = at
	}
	if at.After(entry.LastSeen) {
		entry.LastSeen = at
	}
	if !ok {
		// Evict only after LastSeen is set: a brand-new entry still has the
		// zero time here, and would otherwise sort as the oldest and be the
		// first one dropped.
		r.evictOldest()
	}
	return entry
}

// evictOldest drops least-recently-seen entries once the roster exceeds its
// bound, keeping long-running sessions in busy channels from growing without
// limit.
func (r *Roster) evictOldest() {
	if len(r.entries) <= rosterMaxEntries+rosterEvictionSlack {
		return
	}
	keys := slices.Collect(maps.Keys(r.entries))
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(r.entries[a].LastSeen.Compare(r.entries[b].LastSeen), cmp.Compare(a, b))
	})
	for _, key := range keys[:len(r.entries)-rosterMaxEntries] {
		if entry := r.entries[key]; entry != nil && entry.Present {
			r.presentCount--
		}
		delete(r.entries, key)
	}
}

func (r *Roster) setPresent(entry *Chatter, present bool) {
	if entry.Present == present {
		return
	}
	entry.Present = present
	if present {
		r.presentCount++
	} else {
		r.presentCount--
	}
}

// ObserveMessage folds a chat message into the roster. Messages are the only
// source of display names, colors, and badges, so this is what populates the
// metadata that membership events cannot carry.
func (r *Roster) ObserveMessage(message twitch.ChatMessage) {
	if entry := r.observeAuthor(message); entry != nil {
		entry.Messages++
	}
}

// ObserveSelf records the signed-in user's own identity from a USERSTATE
// (SelfRoster). A USERSTATE is not a chat message, so it counts
// none.
func (r *Roster) ObserveSelf(login string, state twitch.UserState, at time.Time) {
	r.observeAuthor(twitch.ChatMessage{
		AuthorLogin: login,
		DisplayName: state.DisplayName,
		AuthorColor: state.AuthorColor,
		Badges:      state.Badges,
		Timestamp:   at,
	})
}

// observeAuthor folds the author of message into the roster without counting
// the message, and returns the author's entry, or nil when it names nobody.
func (r *Roster) observeAuthor(message twitch.ChatMessage) *Chatter {
	if r == nil {
		return nil
	}
	login := strings.TrimSpace(message.AuthorLogin)
	if login == "" {
		login = strings.TrimSpace(message.DisplayName)
	}
	at := message.Timestamp
	if at.IsZero() {
		at = time.Now()
	}
	entry := r.ensure(login, at)
	if entry == nil {
		return nil
	}
	if name := strings.TrimSpace(message.DisplayName); name != "" && name != entry.DisplayName {
		entry.DisplayName, entry.displayNameLower = name, strings.ToLower(name)
	}
	if color := strings.TrimSpace(message.AuthorColor); color != "" {
		entry.Color = color
	}
	// Anyone sending a message is in the channel, whatever membership last
	// said - a PART can arrive late or be missed entirely.
	r.setPresent(entry, true)
	applyBadgeRoles(entry, message.Badges)
	return entry
}

// ObserveMembership folds a JOIN/PART into the roster.
func (r *Roster) ObserveMembership(event twitch.MembershipEvent) {
	if r == nil {
		return
	}
	at := event.At
	if at.IsZero() {
		at = time.Now()
	}
	r.membershipSeen = true
	entry := r.ensure(event.Login, at)
	if entry == nil {
		return
	}
	r.setPresent(entry, event.Type == twitch.MembershipJoin)
}

// applyBadgeRoles adds the roles Twitch badge sets grant to entry. Roles are
// sticky within a session: a message that arrives without badges (Twitch
// omits them in some contexts) must not silently demote a known moderator.
func applyBadgeRoles(entry *Chatter, badges []twitch.Badge) {
	for _, badge := range badges {
		role := twitch.RoleFromBadgeSet(badge.SetID)
		entry.Roles |= role
		if role != twitch.RoleSubscriber {
			continue
		}
		if months, err := strconv.Atoi(strings.TrimSpace(badge.Info)); err == nil && months > entry.SubscribedMonths {
			entry.SubscribedMonths = months
		}
	}
}

// ApplyFollowers marks chatters that appear in a Get Channel Followers page.
// Only logins already known to the roster are recorded, so polling followers
// never invents chatters who have not been seen in this channel.
func (r *Roster) ApplyFollowers(followers []broadcast.Follower) {
	if r == nil {
		return
	}
	for _, follower := range followers {
		key := strings.ToLower(strings.TrimSpace(follower.UserLogin))
		if key == "" {
			continue
		}
		entry, ok := r.entries[key]
		if !ok {
			continue
		}
		entry.FollowKnown = true
		entry.FollowsSince = follower.FollowedAt
	}
}

// Lookup returns the chatter known under login, case-insensitively.
func (r *Roster) Lookup(login string) (*Chatter, bool) {
	if r == nil || r.entries == nil {
		return nil, false
	}
	entry, ok := r.entries[strings.ToLower(strings.TrimSpace(login))]
	return entry, ok
}

// MembershipSeen reports whether Twitch has ever sent membership for this
// channel, which decides what ActiveCount counts.
func (r *Roster) MembershipSeen() bool {
	return r.membershipSeen
}

// ActiveCount reports how many chatters are currently considered active.
//
// When Twitch is sending membership for this channel, that is JOIN/PART
// presence. When it is not - large channels, or before the first batch
// arrives - it falls back to counting chatters who spoke within
// rosterActiveWindow, which is the only presence signal available.
func (r *Roster) ActiveCount(now time.Time) int {
	if r == nil {
		return 0
	}
	if r.membershipSeen {
		return r.presentCount
	}
	if now.IsZero() {
		return 0
	}
	count := 0
	for _, entry := range r.entries {
		if entry.Messages > 0 && now.Sub(entry.LastSeen) <= rosterActiveWindow {
			count++
		}
	}
	return count
}

// Completions returns logins matching prefix for @mention autocomplete,
// ranked by how recently each chatter was seen so the people currently
// talking come first. An empty prefix lists everyone, most recent first.
//
// The strip shows at most limit names, so the scan keeps that many. Sorting
// every match was a large part of a composer frame on a full roster.
func (r *Roster) Completions(prefix string, limit int) []*Chatter {
	if r == nil || limit <= 0 {
		return nil
	}
	prefix = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(prefix, "@")))
	ranked := make([]*Chatter, 0, limit)
	for _, entry := range r.entries {
		if !completionMatches(entry, prefix) {
			continue
		}
		ranked = insertRankedCompletion(ranked, entry, limit)
	}
	return ranked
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

// insertRankedCompletion puts entry into ranked, which is ordered newest
// first and by login when the times match, and drops the tail past limit.
func insertRankedCompletion(ranked []*Chatter, entry *Chatter, limit int) []*Chatter {
	if len(ranked) == limit && !completionRanksBefore(entry, ranked[limit-1]) {
		return ranked
	}
	index := len(ranked)
	for i, current := range ranked {
		if completionRanksBefore(entry, current) {
			index = i
			break
		}
	}
	if len(ranked) < limit {
		ranked = append(ranked, nil)
	}
	copy(ranked[index+1:], ranked[index:len(ranked)-1])
	ranked[index] = entry
	return ranked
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
