package irc

import (
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch/adaptertest"
)

// fuzzWireLineSeeds are well-formed Twitch lines with the hostile payload in
// their display fields, beside the malformed lines gempir panics on.
var fuzzWireLineSeeds = []string{
	"@badge-info=subscriber/" + adaptertest.Hostile + ";badges=" + adaptertest.HostileBadgeSet + "/" + adaptertest.HostileBadgeVersion +
		";color=#FF0000;display-name=Viewer" + adaptertest.Hostile + ";emotes=25:0-4;id=m1;room-id=1;tmi-sent-ts=1760270400000;user-id=2" +
		" :viewer!viewer@viewer.tmi.twitch.tv PRIVMSG #alpha :Kappa " + adaptertest.Hostile,
	"@reply-parent-msg-id=p;reply-parent-user-login=parent" + adaptertest.Hostile + ";reply-parent-msg-body=" + adaptertest.Hostile +
		" :viewer!viewer@viewer.tmi.twitch.tv PRIVMSG #alpha :\x01ACTION " + adaptertest.Hostile + "\x01",
	"@msg-id=raid;system-msg=" + adaptertest.Hostile + ";login=raider;msg-param-viewerCount=3 :tmi.twitch.tv USERNOTICE #alpha :" + adaptertest.Hostile,
	"@msg-id=slow_on :tmi.twitch.tv NOTICE #alpha :" + adaptertest.Hostile,
	"@room-id=1;target-user-id=2;ban-duration=600 :tmi.twitch.tv CLEARCHAT #alpha :target" + adaptertest.Hostile,
	"@login=viewer" + adaptertest.Hostile + ";target-msg-id=m1 :tmi.twitch.tv CLEARMSG #alpha :" + adaptertest.Hostile,
	"@room-id=1;slow=30 :tmi.twitch.tv ROOMSTATE #alpha",
	"@badges=moderator/1;color=;display-name=Me" + adaptertest.Hostile + " :tmi.twitch.tv USERSTATE #alpha",
	":viewer" + adaptertest.Hostile + "!viewer@viewer.tmi.twitch.tv JOIN #alpha",
	":viewer" + adaptertest.Hostile + "!viewer@viewer.tmi.twitch.tv PART #alpha",
	":tmi.twitch.tv RECONNECT",
	":tmi.twitch.tv 421 viewer WHO :Unknown command " + adaptertest.Hostile,
}

// FuzzWireLineIsDisplaySafe sends a line from Twitch through the path a
// managed session takes: parseWireLine, then normalizeMessage. It must not
// panic, and every display field of the event must be display-safe (ADR
// 0012); identifiers and the verbatim diagnostic maps are exempt.
func FuzzWireLineIsDisplaySafe(f *testing.F) {
	for _, line := range slices.Concat(fuzzWireLineSeeds, malformedProbeLines) {
		f.Add(line)
	}
	exempt := slices.Concat(adaptertest.IdentifierPaths, ircRawFieldPaths)
	at := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, line string) {
		message, err := parseWireLine(line)
		if err != nil {
			return
		}
		adaptertest.AssertDisplaySafe(t, normalizeMessage(message, at), exempt...)
	})
}
