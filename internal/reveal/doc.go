// Package reveal provides deterministic, grapheme-safe reveal state for
// rendered chat rows.
//
// Reveal operates on internal/render fragments instead of raw strings. Normal
// text, including foreground-colored text, is split by the grapheme clusters
// of internal/termtext, the segmentation the renderer lays rows out with,
// while preserving style metadata on each unit. Semantic tokens such as
// mentions, emoji fallbacks, emote fallbacks, metadata, and fragments with
// style modifiers or asset references reveal as complete units. The queue is
// bounded; when it overflows, the oldest queued reveal is completed immediately
// and returned to the caller so it can be rendered statically instead of being
// dropped.
package reveal
