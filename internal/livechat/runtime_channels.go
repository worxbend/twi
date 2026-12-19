package livechat

import (
	"maps"
	"slices"
	"sync"
)

// runtimeChannels remembers the channels the user joined or parted after
// startup, so a replacement transport can be put back into the same set.
type runtimeChannels struct {
	mu sync.Mutex
	// latest holds only the last action per channel: true joined, false parted.
	latest map[string]bool
}

// runtimeReplay is what one replacement transport must replay.
type runtimeReplay struct{ joined, parted []string }

func (r runtimeReplay) empty() bool { return len(r.joined) == 0 && len(r.parted) == 0 }

func (r *runtimeChannels) recordJoin(channel string) { r.record(channel, true) }
func (r *runtimeChannels) recordPart(channel string) { r.record(channel, false) }

// isJoined reports whether channel is currently joined, falling back to
// startup when no runtime join or part has overridden it.
func (r *runtimeChannels) isJoined(channel string, startup map[string]bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if joined, ok := r.latest[channel]; ok {
		return joined
	}
	return startup[channel]
}

func (r *runtimeChannels) record(channel string, joined bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.latest == nil {
		r.latest = map[string]bool{}
	}
	r.latest[channel] = joined
}

// snapshot sorts both lists, so every replay issues the same commands in the
// same order.
func (r *runtimeChannels) snapshot() runtimeReplay {
	r.mu.Lock()
	defer r.mu.Unlock()
	var replay runtimeReplay
	for _, channel := range slices.Sorted(maps.Keys(r.latest)) {
		if r.latest[channel] {
			replay.joined = append(replay.joined, channel)
		} else {
			replay.parted = append(replay.parted, channel)
		}
	}
	return replay
}
