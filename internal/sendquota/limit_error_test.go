package sendquota

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestLimitErrorNamesTheBindingLimit is the NET-027 regression: every
// refusal read as the 20-per-30s account window, though the one-second
// per-channel pace refuses too. A FailFast refusal now says which limit binds
// and when to retry, and still matches ErrLimited.
func TestLimitErrorNamesTheBindingLimit(t *testing.T) {
	for _, tc := range []struct {
		name       string
		earlier    []string // channels already sent to at fixedNow
		channel    string
		wantReason LimitReason
		wantRetry  time.Duration
	}{
		{"channel pace", []string{"alpha"}, "alpha", ChannelPace, time.Second},
		{"account window", leaseChannels("room", 20), "other", AccountWindow, 30 * time.Second},
		{"window outlasts pace", leaseChannels("room", 20), "room0", AccountWindow, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := testStore(t.TempDir())
			for _, channel := range tc.earlier {
				if err := store.AcquireForRole(context.Background(), failFast("account", channel)); err != nil {
					t.Fatal(err)
				}
			}

			err := store.AcquireForRole(context.Background(), failFast("account", tc.channel))

			if !errors.Is(err, ErrLimited) {
				t.Fatalf("error = %v, want one matching ErrLimited", err)
			}
			limit, ok := errors.AsType[*LimitError](err)
			if !ok {
				t.Fatalf("error = %T, want *LimitError", err)
			}
			if limit.Reason != tc.wantReason || limit.RetryAfter != tc.wantRetry {
				t.Fatalf("limit = %+v, want reason %v retry %s", *limit, tc.wantReason, tc.wantRetry)
			}
		})
	}
}

func TestLimitErrorText(t *testing.T) {
	for _, tc := range []struct {
		limit LimitError
		want  string
	}{
		{LimitError{Reason: ChannelPace, RetryAfter: time.Second}, "local Twitch send quota exhausted: per-channel pace; retry in 1s"},
		{LimitError{Reason: AccountWindow, RetryAfter: 30 * time.Second}, "local Twitch send quota exhausted: account 30-second window; retry in 30s"},
		{LimitError{Reason: ChannelPace, RetryAfter: time.Nanosecond}, "local Twitch send quota exhausted: per-channel pace; retry in 1s"},
		{LimitError{Reason: AccountWindow, RetryAfter: 2*time.Second + time.Millisecond}, "local Twitch send quota exhausted: account 30-second window; retry in 3s"},
	} {
		if got := tc.limit.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
	if got := fmt.Sprint(LimitReason(0)); got != "unknown limit" {
		t.Errorf("zero LimitReason = %q, want %q", got, "unknown limit")
	}
}
