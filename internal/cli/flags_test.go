package cli

import (
	"testing"
)

// --channel and --channels accumulate into one list, so a comma-separated
// batch and repeated single flags can be mixed freely.
func TestChatChannelFlagsAccumulateAndSplitCommas(t *testing.T) {
	t.Parallel()
	var flags channelFlags
	for _, value := range []string{"one", "#two,three", " four "} {
		if err := flags.Set(value); err != nil {
			t.Fatalf("Set(%q) error = %v", value, err)
		}
	}
	if got, want := flags.String(), "one,two,three,four"; got != want {
		t.Fatalf("channels = %q, want %q", got, want)
	}
	if err := flags.Set(" , "); err == nil {
		t.Fatal("Set(\" , \") error = nil, want an empty-channel error")
	}
}
