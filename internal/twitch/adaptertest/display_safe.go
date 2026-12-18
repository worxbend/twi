// Package adaptertest holds test helpers shared by the Twitch adapters'
// tests. Production code must not import it.
package adaptertest

import (
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// Hostile is display text an attacker could send: a CSI that clears the
// screen, a bidi override, and a C1 CSI encoded as valid UTF-8. Adapter
// escape tests put it in every display field so both adapters face the same
// input.
const Hostile = "hi\x1b[2J\u202e\u009bthere"

// HostileBadgeSet and HostileBadgeVersion are a badge set and version as an
// attacker could send them. With Hostile as the badge info, both adapters
// must normalize the badge to SafeHostileBadge.
const (
	HostileBadgeSet     = "subscriber" + Hostile
	HostileBadgeVersion = "12" + Hostile
)

// SafeHostileBadge is the badge both adapters produce from HostileBadgeSet,
// HostileBadgeVersion and Hostile as its info: every field through
// textsafe.Display, because all three are display fields (ADR 0012).
func SafeHostileBadge() twitch.Badge {
	return twitch.Badge{SetID: textsafe.Display(HostileBadgeSet), ID: textsafe.Display(HostileBadgeVersion), Info: textsafe.Display(Hostile)}
}

// AssertDisplaySafe fails t for every string reachable from ev that
// textsafe.Display would change (ADR 0012).
//
// It walks the event by reflection rather than checking a list of fields, so
// a field added later is covered without anyone remembering it. exempt names
// field paths, such as "Message.RawTags", that hold protocol data kept
// verbatim on purpose.
func AssertDisplaySafe(t testing.TB, ev twitch.Event, exempt ...string) {
	t.Helper()
	skip := make(map[string]bool, len(exempt))
	for _, path := range exempt {
		skip[path] = true
	}
	walker := displayWalker{t: t, exempt: skip}
	walker.walk(reflect.ValueOf(ev), "")
}

type displayWalker struct {
	t      testing.TB
	exempt map[string]bool
}

func (w displayWalker) walk(v reflect.Value, path string) {
	w.t.Helper()
	if w.exempt[path] {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if textsafe.NeedsSanitizing(v.String()) {
			w.t.Errorf("%s = %q is not display-safe; the adapter must apply textsafe.Display", path, v.String())
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			w.walk(v.Elem(), path)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			w.walk(v.Field(i), childPath(path, v.Type().Field(i).Name))
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			w.walk(v.Index(i), path)
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			w.walk(key, path)
			w.walk(v.MapIndex(key), path)
		}
	}
}

func childPath(parent, field string) string {
	if parent == "" {
		return field
	}
	return parent + "." + field
}
