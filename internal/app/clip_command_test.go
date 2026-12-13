package app

import (
	"testing"

	"github.com/worxbend/twi/internal/app/widget"
)

func TestParseClipCommandRecognizesVariants(t *testing.T) {
	cases := []struct {
		name       string
		draft      string
		wantOK     bool
		wantErr    bool
		wantStart  string
		wantEnd    string
		wantHasEnd bool
	}{
		{name: "not a clip command", draft: "hello there", wantOK: false},
		{name: "bare clip", draft: "/clip", wantOK: true},
		{name: "single offset", draft: "/clip T-5m", wantOK: true, wantStart: "5m"},
		{name: "two offsets", draft: "/CLIP T-4m T-2m", wantOK: true, wantStart: "4m", wantHasEnd: true, wantEnd: "2m"},
		{name: "too many args", draft: "/clip T-4m T-2m T-1m", wantOK: true, wantErr: true},
		{name: "bad unit", draft: "/clip T-5x", wantOK: true, wantErr: true},
		{name: "malformed token", draft: "/clip 5m", wantOK: true, wantErr: true},
		{name: "start not before end", draft: "/clip T-2m T-4m", wantOK: true, wantErr: true},
		{name: "offset overflows duration", draft: "/clip T-99999999999h", wantOK: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			offsets, ok, err := widget.ParseClipCommand(tc.draft)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if tc.wantStart != "" && (!offsets.HasStart || offsets.StartLabel != tc.wantStart) {
				t.Fatalf("offsets = %#v, want start label %q", offsets, tc.wantStart)
			}
			if offsets.HasEnd != tc.wantHasEnd {
				t.Fatalf("HasEnd = %v, want %v", offsets.HasEnd, tc.wantHasEnd)
			}
			if tc.wantHasEnd && offsets.EndLabel != tc.wantEnd {
				t.Fatalf("EndLabel = %q, want %q", offsets.EndLabel, tc.wantEnd)
			}
		})
	}
}

func TestFormatClipOffsetsNamesTheRequestedRange(t *testing.T) {
	cases := map[string]string{
		"/clip":           "",
		"/clip T-5m":      "requested 5m ago -> now",
		"/clip T-4m T-2m": "requested 4m ago -> 2m ago",
	}
	for draft, want := range cases {
		offsets, _, err := widget.ParseClipCommand(draft)
		if err != nil {
			t.Fatalf("parseClipCommand(%q) err = %v", draft, err)
		}
		if got := widget.FormatClipOffsets(offsets); got != want {
			t.Fatalf("formatClipOffsets(%q) = %q, want %q", draft, got, want)
		}
	}
}
