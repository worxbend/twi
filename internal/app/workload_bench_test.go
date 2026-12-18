package app

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

type tuiWorkload struct {
	name                        string
	channels, backlog, arrivals int
	animation                   string
}

var tuiWorkloads = []tuiWorkload{
	{"quiet-one", 1, 0, 0, "off"},
	{"quiet-many", 100, 0, 0, "fast"},
	{"busy-one", 1, config.DefaultScrollbackLimit, 10, "off"},
	{"busy-many", 10, config.DefaultScrollbackLimit, 10, "off"},
	{"busy-animated", 10, config.DefaultScrollbackLimit, 10, "fast"},
}

func workloadMessage(channel string, index int, at time.Time) twitch.ChatMessage {
	return twitch.ChatMessage{ID: fmt.Sprintf("workload-%s-%d", channel, index), Channel: channel, AuthorID: fmt.Sprintf("user%d", index%64), AuthorLogin: fmt.Sprintf("viewer%d", index%64), DisplayName: fmt.Sprintf("Viewer%d", index%64), AuthorColor: "#9146ff", Timestamp: at, Type: twitch.MessageTypeChat, Text: fmt.Sprintf("chat line %d with Unicode 視聴者 😀 and representative words wrapping in a narrow pane", index)}
}
func newWorkloadModel(workload tuiWorkload) (shellModel, *appFakeClock) {
	at := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	clock := &appFakeClock{now: at}
	return buildWorkloadModel(workload, clock, at), clock
}

func buildWorkloadModel(workload tuiWorkload, clock reveal.Clock, at time.Time) shellModel {
	return buildWorkloadFrom(workload, clock, at, workloadMessage)
}

func buildWorkloadFrom(
	workload tuiWorkload,
	clock reveal.Clock,
	at time.Time,
	message func(string, int, time.Time) twitch.ChatMessage,
) shellModel {
	cfg := config.Default()
	cfg.UI.AnimationMode = display.MotionMode(workload.animation)
	cfg.Chat.DefaultChannels = make([]string, workload.channels)
	for i := range workload.channels {
		cfg.Chat.DefaultChannels[i] = fmt.Sprintf("channel%d", i)
	}
	model := newShellModel(cfg.Chat.DefaultChannels[0], cfg.Shell(), clock)
	model.width, model.height = 120, 40
	model.frames.lastFrameAt = at
	for _, channel := range cfg.Chat.DefaultChannels {
		state := model.channels.ensure(channel)
		state.status = livechat.ConnectionState{Status: livechat.ConnectionConnected, Channel: channel, At: at}
		state.timeline.seedSettled(make([]twitch.ChatMessage, workload.backlog))
		for index := range workload.backlog {
			state.timeline.messages[index] = message(channel, index, at.Add(-time.Duration(workload.backlog-index)*time.Second))
		}
		// seedSettled classified the empty placeholders. Classify the
		// messages just written while their tags are still on the struct.
		state.timeline.traits = nil
		state.timeline.reclassify()
		state.timeline.parkSettledRawTags()
	}
	_ = model.View()
	return model
}

// BenchmarkTUIWorkload measures complete model updates and a redraw. A busy
// frame supplies ten messages across the selected channels, then advances the
// shared 100ms chrome clock and the 20ms reveal clock five times.
// busy-many-batched delivers those ten arrivals as one batch. No commands
// open network connections or system notification processes in this fixture.
func BenchmarkTUIWorkload(b *testing.B) {
	for _, workload := range tuiWorkloads {
		b.Run(workload.name, func(b *testing.B) {
			h, clock := newWorkloadHarness(b, workload)
			channels := harnessChannelNames(h)
			next := workload.backlog
			warmRenderCaches(h.m)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				for arrival := range workload.arrivals {
					channel := channels[arrival%len(channels)]
					h.send(chatClientMessageMsg{message: workloadMessage(channel, next, clock.now), ok: true})
					next++
				}
				clock.now = clock.now.Add(defaultFrameInterval)
				h.send(frameMsg{At: clock.now})
				if workload.animation != "off" {
					for range 5 {
						h.send(revealTickMsg{})
					}
				}
				_ = harnessDraw(h)
			}
			b.StopTimer()
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "frames/s")
			b.ReportMetric(float64(workload.arrivals)*float64(b.N)/b.Elapsed().Seconds(), "messages/s")
			b.ReportMetric(float64(len(h.messages())), "backlog/channel")
			runtime.KeepAlive(h)
		})
	}
	benchmarkBatchedWorkload(b)
}

func benchmarkBatchedWorkload(b *testing.B) {
	batched := tuiWorkload{
		name:      "busy-many-batched",
		channels:  10,
		backlog:   config.DefaultScrollbackLimit,
		arrivals:  10,
		animation: "off",
	}
	b.Run(batched.name, func(b *testing.B) {
		h, clock := newWorkloadHarness(b, batched)
		channels := harnessChannelNames(h)
		next := batched.backlog
		warmRenderCaches(h.m)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			messages := make([]twitch.ChatMessage, batched.arrivals)
			for arrival := range batched.arrivals {
				messages[arrival] = workloadMessage(channels[arrival%len(channels)], next, clock.now)
				next++
			}
			h.send(chatClientMessageBatchMsg{messages: messages, ok: true})
			clock.now = clock.now.Add(defaultFrameInterval)
			h.send(frameMsg{At: clock.now})
			_ = harnessDraw(h)
		}
		b.StopTimer()
		b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "frames/s")
		b.ReportMetric(float64(batched.arrivals)*float64(b.N)/b.Elapsed().Seconds(), "messages/s")
		b.ReportMetric(float64(len(h.messages())), "backlog/channel")
		runtime.KeepAlive(h)
	})
}

// BenchmarkMinuteBoundaryFrame measures a busy-one redraw whose clock crosses
// a minute, against the same redraw one frame later. The row cache keys on
// the time text each row draws, so the boundary frame must stay near the
// steady one: the budget is 2x (docs/tui-performance.md). Every author is in
// the roster, as in a live channel, so each "seen" age changes at the
// boundary. The grouped- pair draws those ages in group headers. Each op
// rewinds off the clock so every measured op pays the crossing, not just the
// first.
func BenchmarkMinuteBoundaryFrame(b *testing.B) {
	for _, layout := range []string{"", "grouped-"} {
		for _, step := range []struct {
			name string
			d    time.Duration
		}{
			{name: "steady", d: defaultFrameInterval},
			{name: "boundary", d: minuteBoundaryStep},
		} {
			b.Run(layout+step.name, func(b *testing.B) {
				paint, base := newMinuteBoundaryFixture(b, layout != "")
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					paint(base.Add(step.d))
					b.StopTimer()
					paint(base)
					b.StartTimer()
				}
			})
		}
	}
}

// minuteBoundaryStep moves the clock of a newMinuteBoundaryFixture across a
// minute.
const minuteBoundaryStep = 61 * time.Second

// newMinuteBoundaryHarness is a busy-one harness, grouped by ctrl+g when
// grouped is set, whose roster has seen every author.
func newMinuteBoundaryHarness(tb testing.TB, grouped bool) (*shellHarness, *appFakeClock) {
	tb.Helper()
	h, clock := newWorkloadHarness(tb, workloadNamed(tb, "busy-one"))
	if grouped {
		h.press(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	}
	for _, message := range h.messages() {
		harnessActiveRoster(h).ObserveMessage(message)
	}
	return h, clock
}

// newMinuteBoundaryFixture builds the BenchmarkMinuteBoundaryFrame fixture: a
// newMinuteBoundaryHarness painted once at base. paint moves the clock to at
// and redraws the shell; the closure keeps the harness alive.
func newMinuteBoundaryFixture(tb testing.TB, grouped bool) (paint func(at time.Time), base time.Time) {
	tb.Helper()
	h, clock := newMinuteBoundaryHarness(tb, grouped)
	paint = func(at time.Time) {
		clock.now = at
		h.send(frameMsg{At: at})
		_ = harnessDraw(h)
	}
	base = clock.now
	paint(base)
	return paint, base
}

// BenchmarkIngestScrolled measures chat ingestion while the reader is scrolled
// back from the live tail, the path that must keep the visible page still.
// Each op ingests 100 new messages into a 1000-message backlog, then redraws.
// One untimed op warms the caches. After every op the backlog and offset are
// restored and the viewport that restore invalidated is rebuilt, all off the
// clock, so each op does equal work whatever b.N is.
func BenchmarkIngestScrolled(b *testing.B) {
	const scrolledOffset = 10
	workload := tuiWorkload{name: "scrolled", channels: 1, backlog: 1000, arrivals: 100, animation: "off"}
	h, clock := newWorkloadHarness(b, workload)
	channel := harnessActiveChannel(h)
	harnessSetScroll(h, scrolledOffset)
	backlog := slices.Clone(h.messages())
	next := workload.backlog
	ingestScrolled := func() {
		for range workload.arrivals {
			h.send(chatClientMessageMsg{message: workloadMessage(channel, next, clock.now), ok: true})
			next++
		}
		_ = harnessDraw(h)
		if got := h.scroll(); got <= scrolledOffset {
			b.Fatalf("scrollOffset = %d after ingest, want > %d: the scrolled view was not preserved", got, scrolledOffset)
		}
		b.StopTimer()
		harnessSeedSettled(h, slices.Clone(backlog))
		harnessSetScroll(h, scrolledOffset)
		warmRenderCaches(h.m)
		b.StartTimer()
	}
	ingestScrolled()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ingestScrolled()
	}
	b.StopTimer()
	b.ReportMetric(float64(workload.arrivals)*float64(b.N)/b.Elapsed().Seconds(), "messages/s")
	runtime.KeepAlive(h)
}

// BenchmarkTUIRetainedMemory measures GC-live heap, not cumulative allocations.
// A single fixture is held alive across both samples. Repeated process samples
// absorb runtime/cache noise; timing for this benchmark is not an acceptance metric.
func BenchmarkTUIRetainedMemory(b *testing.B) {
	for _, workload := range tuiWorkloads {
		b.Run(workload.name, func(b *testing.B) {
			reportRetainedMemory(b, workload.channels, func() shellModel {
				model, _ := newWorkloadModel(workload)
				return model
			})
		})
	}
	// busy-one-tags is the PERF-022 check: the same backlog with 20 IRC tags
	// on every message. Compare retained-B/channel with busy-one.
	tagged := tuiWorkload{name: "busy-one-tags", channels: 1, backlog: config.DefaultScrollbackLimit, animation: "off"}
	b.Run(tagged.name, func(b *testing.B) {
		reportRetainedMemory(b, tagged.channels, func() shellModel {
			at := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
			return buildWorkloadFrom(tagged, &appFakeClock{now: at}, at, workloadMessageWithTags)
		})
	})
}

func reportRetainedMemory(b *testing.B, channels int, build func() shellModel) {
	b.Helper()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	model := build()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	live := max(int64(after.HeapAlloc)-int64(before.HeapAlloc), 0)
	b.ResetTimer()
	for b.Loop() {
	}
	b.StopTimer()
	b.ReportMetric(float64(live), "retained-B")
	if channels > 0 {
		b.ReportMetric(float64(live)/float64(channels), "retained-B/channel")
	}
	b.ReportMetric(float64(channels), "channels")
	runtime.KeepAlive(&model)
}

// workloadMessageWithTags is workloadMessage plus 20 realistic PRIVMSG tags.
// Each message owns its map. id and tmi-sent-ts differ per message, as they
// do on the wire; the other values are the repeated ones a real PRIVMSG carries.
func workloadMessageWithTags(channel string, index int, at time.Time) twitch.ChatMessage {
	message := workloadMessage(channel, index, at)
	message.RawTags = map[string]string{
		"badge-info":              "subscriber/24",
		"badges":                  "moderator/1,subscriber/24",
		"client-nonce":            "0123456789abcdef0123456789abcdef",
		"color":                   "#1FD2FF",
		"display-name":            "Karl_Kons",
		"emotes":                  "28087:0-6",
		"first-msg":               "0",
		"flags":                   "",
		"id":                      message.ID,
		"login":                   "karl_kons",
		"mod":                     "1",
		"reply-parent-msg-id":     "",
		"reply-parent-user-login": "",
		"returning-chatter":       "0",
		"room-id":                 "11148817",
		"subscriber":              "1",
		"tmi-sent-ts":             strconv.FormatInt(at.UnixMilli(), 10),
		"turbo":                   "0",
		"user-id":                 "68706331",
		"user-type":               "mod",
	}
	return message
}

func TestQuietOffDoesNotScheduleRedraw(t *testing.T) {
	model, _ := newWorkloadModel(tuiWorkloads[0])
	if scheduleFrameTick(&model) != nil {
		t.Fatal("quiet animation-off model schedules continuous redraw")
	}
}
