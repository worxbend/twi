package irc

import gempir "github.com/gempir/go-twitch-irc/v4"

func (s *managedSession) OnConnect(callback func()) { s.onConnect = callback }

func (s *managedSession) OnPrivateMessage(callback func(gempir.PrivateMessage)) {
	s.onPrivateMessage = callback
}

func (s *managedSession) OnNoticeMessage(callback func(gempir.NoticeMessage)) {
	s.onNoticeMessage = callback
}

func (s *managedSession) OnUserNoticeMessage(callback func(gempir.UserNoticeMessage)) {
	s.onUserNoticeMessage = callback
}

func (s *managedSession) OnRoomStateMessage(callback func(gempir.RoomStateMessage)) {
	s.onRoomStateMessage = callback
}

func (s *managedSession) OnClearChatMessage(callback func(gempir.ClearChatMessage)) {
	s.onClearChatMessage = callback
}

func (s *managedSession) OnClearMessage(callback func(gempir.ClearMessage)) {
	s.onClearMessage = callback
}

func (s *managedSession) OnUserStateMessage(callback func(gempir.UserStateMessage)) {
	s.onUserStateMessage = callback
}

func (s *managedSession) OnUserJoinMessage(callback func(gempir.UserJoinMessage)) {
	s.onUserJoinMessage = callback
}

func (s *managedSession) OnUserPartMessage(callback func(gempir.UserPartMessage)) {
	s.onUserPartMessage = callback
}

func (s *managedSession) OnReconnectMessage(callback func(gempir.ReconnectMessage)) {
	s.onReconnectMessage = callback
}

func (s *managedSession) OnUnsetMessage(callback func(gempir.RawMessage)) {
	s.onUnsetMessage = callback
}
