// Package archtest holds repository-wide architecture tests. It has no
// non-test files and runs under plain go test ./..., so CI needs no extra
// step or tool.
//
// imports_test.go enforces the allowed import edges of ADR 0011
// (docs/adr/0011-bounded-contexts-and-layering.md). Edges that break a rule
// today are listed with the task that removes each. Those lists only shrink:
// an entry whose edge is gone fails as stale.
package archtest
