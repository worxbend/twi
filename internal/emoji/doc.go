// Package emoji provides small Unicode helpers used by render and asset code.
//
// The package keeps emoji detection logic separate from chat rendering so
// every caller classifies an emoji cluster the same way. It imports only the
// standard library: which code points default to emoji presentation comes
// from presentation_table.go, which gen_presentation.go generates from the
// Unicode emoji data pinned in testdata.
package emoji
