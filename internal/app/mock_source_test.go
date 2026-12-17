package app

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/config"
)

// The mock source owns the order of its feed, so the shell cannot see a
// message twice: each one arrives once, in order, mockIncomingDelay apart,
// and then the stream stays quiet until Close.
func TestMockChatSourcePlaysItsFeedOnceInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := incomingMockMessages("example", mockConnectedAt)
		source := newMockChatSource(feed)
		defer source.Close()

		for _, want := range feed {
			start := time.Now()
			got := <-source.Messages()
			if waited := time.Since(start); waited != mockIncomingDelay {
				t.Fatalf("%s arrived after %v, want mockIncomingDelay %v", got.ID, waited, mockIncomingDelay)
			}
			if got.ID != want.ID {
				t.Fatalf("message = %q, want %q", got.ID, want.ID)
			}
		}

		synctest.Sleep(10 * mockIncomingDelay)
		select {
		case extra := <-source.Messages():
			t.Fatalf("feed sent %q after its last message", extra.ID)
		default:
		}
	})
}

func TestMockChatSourceCloseStopsTheFeedAndReleasesItsReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newMockChatSource(incomingMockMessages("example", mockConnectedAt))
		received := make(chan bool)
		go func() {
			_, ok := <-source.Messages()
			received <- ok
		}()
		synctest.Wait()

		if err := source.Close(); err != nil {
			t.Fatalf("Close error = %v", err)
		}
		if ok := <-received; ok {
			t.Fatal("reader got a message after Close, want a closed stream")
		}
		if err := source.Close(); err != nil {
			t.Fatalf("second Close error = %v", err)
		}
	})
}

// The shell reads the mock source like any live one, reports no connection
// change (the mock model is seeded connected), and keeps the live composer
// even though the source cannot send.
func TestMockShellShowsMessagesFromItsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.UI.AnimationMode = "off"
		h := newMockHarness(t, "example", cfg, nil)
		source := newMockChatSource(incomingMockMessages("example", mockConnectedAt))
		defer source.Close()
		h.m.services.client = source

		h.send(nextClientMessageCommand(h.m)())

		messages := h.messages()
		if got := messages[len(messages)-1].ID; got != "mock-live-1" {
			t.Fatalf("last message = %q, want mock-live-1 from the source", got)
		}
		if cmd := nextConnectionStateCommand(h.m); cmd != nil {
			t.Fatal("mock source offered a connection-state stream, want none")
		}
		if view := h.view(); !strings.Contains(view, "Message #example") {
			t.Fatalf("mock composer is not the live one:\n%s", view)
		}
	})
}
