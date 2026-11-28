package doctor

import (
	"context"
	"fmt"
	"net"
	"time"
)

// twitchIRCAddress is the Twitch IRC endpoint live chat connects to; the
// reachability check probes exactly that address and names it in its output.
const twitchIRCAddress = "irc.chat.twitch.tv:6697"

func ProbeTwitchIRCReachability(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()

	dialer := net.Dialer{Timeout: 800 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", twitchIRCAddress)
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
	if err := probe(ctx); err != nil {
		return warnCheck(name, fmt.Sprintf("%s unreachable: %v", twitchIRCAddress, err))
	}
	return okCheck(name, twitchIRCAddress+" reachable")
}
