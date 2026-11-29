// Package assets indexes the emotes a channel can use, for Ctrl+E
// autocomplete search and the composer's quick-select row.
//
// EmoteIndex fetches the global and channel emote lists through an
// EmoteLister (Helix in production), keeps them in memory for a TTL, and
// serves them merged as name-sorted EmoteEntry values. Concurrent lookups of
// one uncached list share one fetch. The package does no image downloading
// and keeps no disk cache.
package assets
