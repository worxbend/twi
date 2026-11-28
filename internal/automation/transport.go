package automation

// Transport names the Twitch interface a record was read from or a message
// was sent through. The values are wire strings: records and send results
// publish them as "transport", and history persists them in payloads and
// capture intervals, so they must never change.
type Transport string

const (
	// TransportIRC is Twitch IRC chat, for reading and for unconfirmed sends.
	TransportIRC Transport = "irc"
	// TransportEventSub is the EventSub WebSocket chat reader.
	TransportEventSub Transport = "eventsub"
	// TransportHelix is the Helix Send Chat Message API.
	TransportHelix Transport = "helix"
)
