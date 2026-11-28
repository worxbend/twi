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

func TestDeliveryDeduperTreatsEmptyIDLikeAnyID(t *testing.T) {
	d := newDeliveryDeduper()
	if !d.firstSeen("") {
		t.Fatal("first empty id reported as a repeat")
	}
	if d.firstSeen("") {
		t.Fatal("second empty id not reported as a repeat")
	}
	for i := range deliveryDedupeWindow {
		d.firstSeen(strconv.Itoa(i))
	}
	if !d.firstSeen("") {
		t.Fatal("empty id still remembered after the window filled")
	}
}
