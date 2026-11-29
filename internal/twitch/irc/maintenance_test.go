package irc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func TestIRCPeriodicAuthFailureClosesSession(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	session.holdOpen()
	client, err := NewClient(Config{Username: "reader", OAuthToken: "oauth:secret", ValidationInterval: time.Millisecond, ValidateOAuth: func(context.Context) error { return errors.New("revoked token") }, sessionFactory: fixedSession(session), reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	failed := false
	for {
		select {
		case event, open := <-events:
			if !open {
				if !failed {
					t.Fatal("auth failure was not reported")
				}
				return
			}
			if event.Kind == twitch.EventError {
				failed = true
			}
		case <-ctx.Done():
			t.Fatal("auth maintenance did not close session")
		}
	}
}
