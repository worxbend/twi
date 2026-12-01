//go:build !unix

package widget

import "time"

// sampleProcessCPUTime has no portable stdlib-only implementation on
// non-Unix platforms (e.g. Windows); CPU% is shown as unavailable there.
func SampleProcessCPUTime() (time.Duration, bool) {
	return 0, false
}
