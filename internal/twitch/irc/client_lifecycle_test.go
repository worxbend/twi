package irc

import (
	"context"
	"testing"
	"testing/synctest"
)

// TestIRCClientCloseStopsConnectLoop is the leak check for the session
// goroutine Connect starts. The auth-refresh loop lives on that goroutine.
// The bubble deadlocks if Close leaves it blocked in ConnectContext.
func TestIRCClientCloseStopsConnectLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := &fakeIRCSession{}
		session.holdOpen()
		client, err := NewClient(Config{
			Username:        "viewer",
			OAuthToken:      "oauth:token",
			Channels:        []string{"example"},
			sessionFactory:  fixedSession(session),
			reserveChannels: newBlockingLease().reserve,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if session.connectCalls() == 0 {
			t.Fatal("Connect returned before the session goroutine blocked")
		}

		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if session.disconnectCalls() == 0 {
			t.Fatal("Close left the session connected")
		}
	})
}
