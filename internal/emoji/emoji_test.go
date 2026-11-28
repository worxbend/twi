package emoji

import "testing"

func TestAssetIDRecognizesStandardClusters(t *testing.T) {
	tests := []struct {
		name    string
		cluster string
		wantID  string
		wantOK  bool
	}{
		{"plain ASCII", "a", "", false},
		{"bare keycap digit", "1", "", false},
		{"single emoji", "👍", "1f44d", true},
		{"emoji with variation selector", "✈️", "2708", true},
		{"skin tone modifier", "👍🏻", "1f44d-1f3fb", true},
		{"zwj sequence", "👨\u200d👩\u200d👧\u200d👦", "1f468-200d-1f469-200d-1f467-200d-1f466", true},
		{"flag pair", "🇫🇮", "1f1eb-1f1ee", true},
		{"keycap with variation selector", "1️⃣", "31-20e3", true},
		{"keycap without variation selector", "1⃣", "31-20e3", true},
		{"consecutive modifiers", "👍🏻🏻", "", false},
		{"modifier without base", "🏻", "", false},
		{"trailing zwj", "👍\u200d", "", false},
		{"leading zwj", "\u200d👍", "", false},
		{"two bases without zwj", "👍👍", "", false},
		{"lone regional indicator", "🇫", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok := AssetID(tt.cluster)
			if ok != tt.wantOK || id != tt.wantID {
				t.Fatalf("AssetID(%q) = %q, %v, want %q, %v", tt.cluster, id, ok, tt.wantID, tt.wantOK)
			}
			if got := IsCluster(tt.cluster); got != tt.wantOK {
				t.Fatalf("IsCluster(%q) = %v, want %v", tt.cluster, got, tt.wantOK)
			}
		})
	}
}

// UI-015: a cluster is an emoji chip only when it asks for, or defaults to,
// emoji presentation. Text-presentation symbols stay ordinary text.
func TestIsClusterHonorsPresentation(t *testing.T) {
	tests := []struct {
		name    string
		cluster string
		want    bool
	}{
		{"black star", "\u2605", false},
		{"check mark", "\u2713", false},
		{"copyright sign", "\u00a9", false},
		{"trade mark sign", "\u2122", false},
		{"smiley with text selector", "\u263a\ufe0e", false},
		{"squared latin letter", "\U0001f130", false},
		{"bare heart is text by default", "\u2764", false},
		{"smiley with emoji selector", "\u263a\ufe0f", true},
		{"heart with emoji selector", "\u2764\ufe0f", true},
		{"grinning face", "\U0001f600", true},
		{"high voltage", "\u26a1", true},
		{"thumbs up with skin tone", "\U0001f44d\U0001f3fd", true},
		{"flag", "\U0001f1fa\U0001f1e6", true},
		{"keycap digit with selector", "1\ufe0f\u20e3", true},
		{"keycap hash without selector", "#\u20e3", true},
		{"zwj family", "\U0001f468\u200d\U0001f469\u200d\U0001f467", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsCluster(tt.cluster); got != tt.want {
				t.Fatalf("IsCluster(%q) = %v, want %v", tt.cluster, got, tt.want)
			}
		})
	}
}
