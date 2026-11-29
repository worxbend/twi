package app

import "github.com/worxbend/twi/internal/livechat"

// Temporary forwarders while callers move to internal/livechat (T-095).
// The last T-095 step deletes this file.

type (
	ChatSource           = livechat.Source
	ChatSender           = livechat.Sender
	ChatTransportFactory = livechat.ChatTransportFactory
	ChatRecorder         = livechat.Recorder
	ConnectionState      = livechat.ConnectionState
	ConnectionStatus     = livechat.ConnectionStatus
	SendRequest          = livechat.SendRequest
	SendResult           = livechat.SendResult
	ServiceChatSource    = livechat.ServiceSource
	ServiceIRCClient     = livechat.IRCSource
	HistoryChatSource    = livechat.HistorySource
)

const (
	ConnectionConnecting   = livechat.ConnectionConnecting
	ConnectionConnected    = livechat.ConnectionConnected
	ConnectionReconnecting = livechat.ConnectionReconnecting
	ConnectionDisconnected = livechat.ConnectionDisconnected
	ConnectionClosed       = livechat.ConnectionClosed
	ConnectionFailed       = livechat.ConnectionFailed
)

var (
	ErrReconnectUnavailable = livechat.ErrReconnectUnavailable
	ErrReconnectInProgress  = livechat.ErrReconnectInProgress
	ErrLiveChatClientClosed = livechat.ErrClosed
	ErrLiveChatDisconnected = livechat.ErrDisconnected

	NewServiceChatSource = livechat.NewServiceSource
	NewServiceIRCClient  = livechat.NewIRCSource
	NewHistoryChatSource = livechat.NewHistorySource
)
