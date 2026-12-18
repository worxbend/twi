package doctor

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestReachabilityProbesEveryEndpointAtOnce: each probe waits until all
// three have started, so the check passes only when they run concurrently;
// run one at a time, the first would wait out the shared timeout.
func TestReachabilityProbesEveryEndpointAtOnce(t *testing.T) {
	t.Parallel()
	var (
		mu      sync.Mutex
		probed  []string
		started sync.WaitGroup
	)
	started.Add(len(twitchEndpoints))
	all := make(chan struct{})
	go func() { started.Wait(); close(all) }()
	check := reachabilityCheck(t.Context(), func(ctx context.Context, address string) error {
		mu.Lock()
		probed = append(probed, address)
		mu.Unlock()
		started.Done()
		select {
		case <-all:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if check.Status != StatusOK {
		t.Fatalf("check = %+v, want every endpoint reachable", check)
	}
	slices.Sort(probed)
	if want := []string{"api.twitch.tv:443", "eventsub.wss.twitch.tv:443", "irc.chat.twitch.tv:6697"}; !slices.Equal(probed, want) {
		t.Fatalf("probed %v, want %v", probed, want)
	}
}

// TestReachabilityProbesShareOneTimeout: every probe gets the check's
// context, which ends within reachabilityTimeout.
func TestReachabilityProbesShareOneTimeout(t *testing.T) {
	t.Parallel()
	var bounded atomic.Int32
	reachabilityCheck(t.Context(), func(ctx context.Context, _ string) error {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= reachabilityTimeout {
			bounded.Add(1)
		}
		return nil
	})
	if got := bounded.Load(); got != int32(len(twitchEndpoints)) {
		t.Fatalf("%d of %d probes ran under the check's timeout", got, len(twitchEndpoints))
	}
}

// TestProbeTLSCompletesAHandshakeWithoutARequest: a listener that accepts
// and hangs up fails the probe, as a server whose certificate does not
// verify does, and the probe sends that server no HTTP request.
func TestProbeTLSCompletesAHandshakeWithoutARequest(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := ProbeTLS(ctx, listener.Addr().String()); err == nil {
		t.Fatal("a TCP connection without a TLS handshake passed the probe")
	}
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	if err := ProbeTLS(ctx, server.Listener.Addr().String()); err == nil {
		t.Fatal("a certificate no root trusts passed the probe")
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("the probe sent %d HTTP requests, want none", n)
	}
}
