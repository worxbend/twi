package eventsub

// deliveryDedupeWindow is how many recent notification message ids are
// remembered.
const deliveryDedupeWindow = 4096

// deliveryDeduper remembers the most recent notification message ids, so a
// notification Twitch delivers twice is emitted once. The ids sit in a fixed
// ring; the oldest is forgotten first.
type deliveryDeduper struct {
	seen  map[string]struct{}
	ring  [deliveryDedupeWindow]string
	next  int
	count int
}

func newDeliveryDeduper() *deliveryDeduper {
	return &deliveryDeduper{seen: make(map[string]struct{})}
}

// firstSeen records id and reports whether it was not remembered yet.
// Empty IDs are not recorded so notifications without a delivery ID are never
// dropped as duplicates and never consume a slot in the dedupe window.
func (d *deliveryDeduper) firstSeen(id string) bool {
	if id == "" {
		return true
	}
	if _, ok := d.seen[id]; ok {
		return false
	}
	if d.count == len(d.ring) {
		delete(d.seen, d.ring[d.next])
	} else {
		d.count++
	}
	d.seen[id] = struct{}{}
	d.ring[d.next] = id
	d.next = (d.next + 1) % len(d.ring)
	return true
}
