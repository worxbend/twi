package eventsub

import (
	"strconv"
	"testing"
)

func TestDeliveryDeduperRemembersWindowAndForgetsOldestFirst(t *testing.T) {
	d := newDeliveryDeduper()
	for i := range deliveryDedupeWindow {
		if !d.firstSeen(strconv.Itoa(i)) {
			t.Fatalf("id %d reported as a repeat on first delivery", i)
		}
	}
	for _, id := range []string{"0", strconv.Itoa(deliveryDedupeWindow - 1)} {
		if d.firstSeen(id) {
			t.Fatalf("id %s inside the window was not reported as a repeat", id)
		}
	}
	if !d.firstSeen("next") {
		t.Fatal("new id reported as a repeat")
	}
	if !d.firstSeen("0") {
		t.Fatal("oldest id still remembered after the window filled")
	}
	if d.firstSeen("2") {
		t.Fatal("id 2 forgotten before id 1")
	}
	if !d.firstSeen("1") {
		t.Fatal("id 1 still remembered after two evictions")
	}
}

func TestDeliveryDeduperAlwaysDeliversEmptyID(t *testing.T) {
	d := newDeliveryDeduper()
	for i := range 3 {
		if !d.firstSeen("") {
			t.Fatalf("empty id delivery %d reported as a repeat", i+1)
		}
	}
	if len(d.seen) != 0 || d.count != 0 {
		t.Fatalf("empty id recorded in deduper: len(seen)=%d count=%d", len(d.seen), d.count)
	}
	if !d.firstSeen("msg-1") || d.firstSeen("msg-1") {
		t.Fatal("non-empty id was not deduplicated")
	}
	for i := 1; i < deliveryDedupeWindow; i++ {
		d.firstSeen(strconv.Itoa(i))
	}
	if !d.firstSeen("") {
		t.Fatal("empty id reported as a repeat on full window")
	}
	if d.firstSeen("msg-1") {
		t.Fatal("empty id evicted an existing id from the window")
	}
}
