package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

// TestViewportRowCountsFollowTheClock holds the minute-boundary shortcut to
// the full rebuild. The clock moves a minute at a time, back a minute, and
// jumps an hour, a day, and nine days, inline and grouped, at two window
// sizes. On the way, timestamps cross from "now" to "1m" and to the clock
// time, and author ages cross into two digits and the next unit up to
// months. Some moves are checked only after the next ones, so off-screen
// rows are judged from cached rows drawn several minutes before.
func TestViewportRowCountsFollowTheClock(t *testing.T) {
	moves := []time.Duration{
		61 * time.Second, 61 * time.Second, 61 * time.Second, 61 * time.Second, 61 * time.Second,
		-61 * time.Second, 61 * time.Second, 61 * time.Second, 50 * time.Minute, 61 * time.Second,
		61 * time.Second, 23 * time.Hour, 61 * time.Second, 9 * 24 * time.Hour, 61 * time.Second,
	}
	for _, layout := range []string{"inline", "grouped"} {
		for _, size := range [][2]int{{120, 40}, {72, 30}} {
			t.Run(fmt.Sprintf("%s/%dx%d", layout, size[0], size[1]), func(t *testing.T) {
				h, clock := newWorkloadHarness(t, tuiWorkload{name: "clock", channels: 1, animation: "off"})
				h.resize(size[0], size[1])
				if layout == "grouped" {
					h.press(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
				}
				seedClockLadder(h, clock.now)
				advanceFrame(h, clock, 0)
				assertViewportMatchesReference(t, h, -1)
				for step, move := range moves {
					advanceFrame(h, clock, move)
					if step%3 == 2 || step == len(moves)-1 {
						assertViewportMatchesReference(t, h, step)
						harnessSetScroll(h, 0)
					}
				}
			})
		}
	}
}

// seedClockLadder seeds 120 messages sent over the last twelve minutes by
// six authors. Each author was first seen, and half followed, 30 seconds
// short of an age boundary: 10m, 1h, 10h, 1d, 10d, and 1mo. Half carry
// broadcaster and subscriber badges, so their grouped headers are long.
// Display names and texts step through lengths cell by cell, so at any
// width some header or row ends where a label one cell wider or narrower
// moves a word to another row.
func seedClockLadder(h *shellHarness, now time.Time) {
	const day = 24 * time.Hour
	ages := []time.Duration{10 * time.Minute, time.Hour, 10 * time.Hour, day, 10 * day, 30 * day}
	channel := harnessActiveChannel(h)
	roster := harnessActiveRoster(h)
	messages := make([]twitch.ChatMessage, 0, 120)
	var followers []broadcast.Follower
	for author, age := range ages {
		login := fmt.Sprintf("ladder%d", author)
		roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: login, DisplayName: login, Timestamp: now.Add(-age + 30*time.Second)})
		if author%2 == 0 {
			followers = append(followers, broadcast.Follower{UserLogin: login, FollowedAt: now.Add(-age + 30*time.Second)})
		}
	}
	for index := range 120 {
		author := index % len(ages)
		message := workloadMessage(channel, index, now.Add(-12*time.Minute+time.Duration(index)*6*time.Second))
		message.AuthorLogin = fmt.Sprintf("ladder%d", author)
		message.DisplayName = message.AuthorLogin + strings.Repeat("x", index%17)
		message.Text = strings.Repeat("w", 1+index%2) + strings.Repeat(" w", 18+index%29)
		if author%2 == 0 {
			message.Badges = []twitch.Badge{{SetID: "broadcaster", ID: "1"}, {SetID: "subscriber", ID: "12", Info: "12"}}
		}
		roster.ObserveMessage(message)
		messages = append(messages, message)
	}
	roster.ApplyFollowers(followers)
	harnessSeedSettled(h, messages)
}
