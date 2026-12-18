package cli

import "time"

// Defaults the commands and the TUI paths that reuse them share; flag help
// prints them. The connect-timeout and history-budget defaults the data
// commands share are in cli/dataflags.
const (
	// defaultRequestTimeout bounds each Twitch API request attempt.
	defaultRequestTimeout = 15 * time.Second
	// liveStartupBufferLimit caps records held until every channel is ready.
	liveStartupBufferLimit = 1024
)
