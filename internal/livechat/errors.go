package livechat

import "errors"

var (
	ErrReconnectUnavailable = errors.New("manual reconnect unavailable for this chat source")
	ErrReconnectInProgress  = errors.New("manual reconnect already in progress")
	ErrClosed               = errors.New("live chat client closed")
	ErrDisconnected         = errors.New("live chat client disconnected; reconnect with ctrl+r")
)
