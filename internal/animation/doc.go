// Package animation renders animated text effects for short chrome labels,
// such as the splash tagline and empty-state headlines.
//
// Effects work on grapheme clusters instead of raw bytes or runes, which keeps
// emoji and combining characters intact, and every frame keeps the label's
// display width so surrounding layout never shifts. Chat rows do not animate
// here; they reveal through internal/reveal.
package animation
