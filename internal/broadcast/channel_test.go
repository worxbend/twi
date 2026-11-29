package broadcast

import "testing"

// TestZeroChannelAPIErrorIsPrintable covers the nil-tolerance documented on
// ChannelAPIError: its other fields are exported, so a struct literal can skip
// the constructor, and an error value that panics when printed is far worse
// than one that reports little.
func TestZeroChannelAPIErrorIsPrintable(t *testing.T) {
	var err ChannelAPIError
	if got := err.Error(); got == "" {
		t.Error("Error() on a zero ChannelAPIError returned an empty string")
	}
	if got := err.Unwrap(); got != nil {
		t.Errorf("Unwrap() on a zero ChannelAPIError = %v, want nil", got)
	}
	var nilErr *ChannelAPIError
	if got := nilErr.Error(); got == "" {
		t.Error("Error() on a nil *ChannelAPIError returned an empty string")
	}
}
