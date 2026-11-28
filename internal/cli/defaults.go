package cli

import "time"

// Defaults shared by the data commands and the TUI paths that reuse them;
// flag help prints them. History retention uses history.DefaultRetentionAge.
const (
	defaultConnectTimeout = 30 * time.Second
	// defaultRequestTimeout bounds each Twitch API request attempt.
	defaultRequestTimeout = 15 * time.Second
	// defaultHistoryBudget is history.DefaultMaxBytes as a --max-bytes value.
	defaultHistoryBudget = "1GiB"
	// liveStartupBufferLimit caps records held until every channel is ready.
	liveStartupBufferLimit = 1024
)
