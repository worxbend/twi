package eventsub

// deliveryDeduper remembers the 4096 most recent notification message ids, so
// a notification Twitch delivers twice is emitted once.
type deliveryDeduper struct {
	seen  map[string]bool
	order []string
}

func newDeliveryDeduper() *deliveryDeduper {
	return &deliveryDeduper{seen: make(map[string]bool), order: make([]string, 0, 4096)}
}

// firstSeen records id and reports whether it was not remembered yet.
func (d *deliveryDeduper) firstSeen(id string) bool {
	if d.seen[id] {
		return false
	}
	d.seen[id] = true
	d.order = append(d.order, id)
	if len(d.order) > 4096 {
		delete(d.seen, d.order[0])
		d.order = d.order[1:]
	}
	return true
}
