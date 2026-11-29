package twitch

import "errors"

// SendReceipt is Twitch's answer to one acknowledged chat send. Sent false
// with a drop code means Twitch received the message and refused to post it.
// Adapters fill it from their wire format; no HTTP or JSON shape leaks here.
type SendReceipt struct {
	MessageID   string
	Sent        bool
	DropCode    string
	DropMessage string
}

// Send failures carry one of these classes so the producer decides retries,
// receipt status and exit code with errors.Is, never with a transport status.
// An unclassified failure is treated as ErrSendOutcomeUnknown.
var (
	// ErrSendOutcomeUnknown marks a send that may have reached Twitch without
	// a reliable answer. It must never be retried.
	ErrSendOutcomeUnknown = errors.New("chat send outcome unknown")
	// ErrSendRejected marks a send Twitch definitively refused; the message
	// was not posted.
	ErrSendRejected = errors.New("chat send rejected")
	// ErrSendForbidden marks a rejection because the sender may not post in
	// this room. Unlike ErrAuthFailed, refreshing the token cannot fix it.
	ErrSendForbidden = errors.New("chat send forbidden")
)
