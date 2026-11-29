package livechat

import (
	"time"

	"github.com/worxbend/twi/internal/chatservice"
)

// Recorder captures what a ServiceSource observes. capture.Recorder
// implements it. No call waits on storage: a recorder that cannot keep up
// stops capture itself and reports that on Errors, so the source never
// forwards recorder failures. The caller owns its lifetime and final flush.
// Recorder health never reaches ConnectionState: the shell reads Errors.
type Recorder interface {
	// Offer hands one service event to capture, which decides what it
	// records (ADR 0008).
	Offer(chatservice.Event)
	// PartChannel ends one channel's coverage and ignores the channel until
	// JoinChannel; the other channels stay covered.
	PartChannel(channel string, at time.Time)
	// JoinChannel captures a parted channel again from its next ready event.
	JoinChannel(channel string)
	// Stop ends coverage for every channel when a service generation stops.
	Stop(at time.Time)
	// Errors reports the terminal recording failure.
	Errors() <-chan error
}
