package doctor

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// twitchEndpoints are the Twitch endpoints twi connects to: IRC chat, the
// Helix API and EventSub WebSocket. The reachability check probes exactly
// these and names them in its output.
var twitchEndpoints = []string{"irc.chat.twitch.tv:6697", "api.twitch.tv:443", "eventsub.wss.twitch.tv:443"}

// reachabilityTimeout bounds the reachability check: every endpoint is
// probed at once within it.
const reachabilityTimeout = 800 * time.Millisecond

// ProbeTLS completes a TLS handshake with address, a host:port, and closes
// the connection without sending a request.
func ProbeTLS(ctx context.Context, address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return conn.Close()
}

func reachabilityCheck(ctx context.Context, probe ReachabilityProbe) Check {
	const name = "twitch reachability"
	if probe == nil {
		return warnCheck(name, "not checked")
	}
	ctx, cancel := context.WithTimeout(ctx, reachabilityTimeout)
	defer cancel()
	errs := make([]error, len(twitchEndpoints))
	var wg sync.WaitGroup
	for i, address := range twitchEndpoints {
		wg.Go(func() { errs[i] = probe(ctx, address) })
	}
	wg.Wait()
	var unreachable, reachable []string
	for i, address := range twitchEndpoints {
		if errs[i] != nil {
			unreachable = append(unreachable, fmt.Sprintf("%s unreachable: %v", address, errs[i]))
		} else {
			reachable = append(reachable, address)
		}
	}
	parts := unreachable
	if len(reachable) > 0 {
		parts = append(parts, strings.Join(reachable, ", ")+" reachable (TLS handshake)")
	}
	if len(unreachable) > 0 {
		return warnCheck(name, strings.Join(parts, "; "))
	}
	return okCheck(name, strings.Join(parts, "; "))
}
