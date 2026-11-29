package history

import "testing"

// The goldens below are the values cursor files carried before the
// fingerprint and selector moved out of the cli; existing files must still
// resume.
func TestSelectionFingerprintMatchesExistingCursorFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		channels          []string
		timeField, events string
		want              string
	}{
		{"one channel", []string{"alpha"}, "event", "messages", "66b557b06c8d9fd318fadebf1517e961ad833e2b61e4379005d1edda5f68dd6e"},
		{"order ignored", []string{"beta", "alpha"}, "received", "all", "02a252ae4ed08a6b00307766a8fe8e848b480e0b3c612698d69dfeee964b1605"},
		{"no channels", nil, "event", "messages", "72b1f233bcf36ee44e87630c5080e7eacc84e9e8362045614141d4619fe36324"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := SelectionFingerprint(tt.channels, tt.timeField, tt.events); got != tt.want {
				t.Fatalf("SelectionFingerprint = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSelectionFingerprintLeavesChannelsUnsorted(t *testing.T) {
	t.Parallel()
	channels := []string{"beta", "alpha"}
	SelectionFingerprint(channels, "event", "messages")
	if channels[0] != "beta" {
		t.Fatalf("channels = %v; the caller's slice was sorted", channels)
	}
}

func TestSelectorKeyMatchesExistingCursorFiles(t *testing.T) {
	t.Parallel()
	got := SelectorKey("1h", "now", "beginning", 5)
	if want := `{"Since":"1h","Until":"now","Offset":"beginning","Last":5}`; got != want {
		t.Fatalf("SelectorKey = %s, want %s", got, want)
	}
}
