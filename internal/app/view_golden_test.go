package app

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/broadcast"
)

var updateViewGoldens = flag.Bool("update", false, "rewrite testdata/views and testdata/status_line goldens")

// maxReportedDiffLines bounds the mismatch report so a shifted frame does
// not flood the test log.
const maxReportedDiffLines = 12

// viewGoldenScene renders one whole frame, ANSI styling stripped.
type viewGoldenScene struct {
	name   string
	render func(t *testing.T) string
}

// TestViewGolden pins whole frames. A split of shell_view.go or the render
// path must leave every frame byte-identical; regenerate with
//
//	go test ./internal/app -run TestViewGolden -update
//
// only for a deliberate visual change, and review the diff.
func TestViewGolden(t *testing.T) {
	// Timestamps render in time.Local; pinning it keeps goldens independent
	// of the machine's TZ. The swap is safe because this test is sequential:
	// parallel tests start only after every sequential test has returned.
	saved := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = saved })

	for _, scene := range viewGoldenScenes() {
		t.Run(scene.name, func(t *testing.T) {
			path := filepath.Join("testdata", "views", scene.name+".txt")
			assertViewGolden(t, path, scene.render(t))
		})
	}
}

func viewGoldenScenes() []viewGoldenScene {
	scenes := make([]viewGoldenScene, 0, 16)
	for _, shot := range screenshotScenes() {
		scenes = append(scenes, viewGoldenScene{
			name:   shot.name,
			render: func(t *testing.T) string { return ansi.Strip(shot.render(t)) },
		})
	}
	return append(scenes,
		viewGoldenScene{name: "empty-channel", render: sceneEmptyChannel},
		viewGoldenScene{name: "narrow-48x10", render: sceneNarrow},
		viewGoldenScene{name: "reply-mode", render: sceneReplyMode},
		viewGoldenScene{name: "overlay-command-palette", render: sceneCommandPalette},
		viewGoldenScene{name: "overlay-inspect", render: sceneInspect},
		viewGoldenScene{name: "overlay-theme-settings", render: sceneThemeSettings},
		viewGoldenScene{name: "overlay-emote-picker", render: sceneEmotePicker},
		viewGoldenScene{name: "overlay-channel-picker", render: sceneChannelPicker},
		viewGoldenScene{name: "overlay-category-picker", render: sceneCategoryPicker},
	)
}

// screenshotHarness wraps the populated screenshot conversation at the
// standard 132x30 screenshot size, grouped layout, claude theme.
func screenshotHarness(t *testing.T) *shellHarness {
	t.Helper()
	return &shellHarness{t: t, m: screenshotModel(t, "claude", "grouped", 132, 30)}
}

func sceneEmptyChannel(t *testing.T) string {
	h := screenshotHarness(t)
	h.channel("pixelforge").timeline.seedSettled(nil)
	return h.view()
}

func sceneNarrow(t *testing.T) string {
	return (&shellHarness{t: t, m: screenshotModel(t, "claude", "grouped", 48, 10)}).view()
}

func sceneReplyMode(t *testing.T) string {
	h := screenshotHarness(t)
	h.press(tea.KeyPressMsg{Text: "r"})
	return h.view()
}

func sceneCommandPalette(t *testing.T) string {
	h := screenshotHarness(t)
	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	return h.view()
}

func sceneInspect(t *testing.T) string {
	h := screenshotHarness(t)
	h.press(tea.KeyPressMsg{Text: "k"}, tea.KeyPressMsg{Text: "K"})
	return h.view()
}

func sceneThemeSettings(t *testing.T) string {
	h := screenshotHarness(t)
	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	return h.view()
}

func sceneEmotePicker(t *testing.T) string {
	h := screenshotHarness(t)
	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	return h.view()
}

func sceneChannelPicker(t *testing.T) string {
	h := screenshotHarness(t)
	h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "c"})
	return h.view()
}

// sceneCategoryPicker opens the picker directly: the key path (Stream Info
// tab, enter on the category field) needs a loaded channel from Helix.
func sceneCategoryPicker(t *testing.T) string {
	h := screenshotHarness(t)
	useBroadcast(&h.m, "", broadcast.Ports{
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Software and Game Development": {ID: "1469308723", Name: "Software and Game Development"},
			"Science & Technology":          {ID: "509670", Name: "Science & Technology"},
			"Just Chatting":                 {ID: "509658", Name: "Just Chatting"},
		}},
	})
	loadStreamInfo(&h.m, broadcast.ChannelInfo{GameName: "Software"})
	h.run(h.m.openCategoryPicker())
	return h.view()
}

func assertViewGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateViewGoldens {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v (create it with -update)", path, err)
	}
	if got != string(want) {
		t.Fatalf("%s differs (-want +got):\n%s\nregenerate with -update only for a deliberate visual change",
			path, lineDiff(string(want), got))
	}
}

// lineDiff lists the lines that differ between want and got, by line number.
func lineDiff(want, got string) string {
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")
	var report strings.Builder
	reported := 0
	for i := range max(len(wantLines), len(gotLines)) {
		wantLine, gotLine := lineOrMissing(wantLines, i), lineOrMissing(gotLines, i)
		if wantLine == gotLine {
			continue
		}
		if reported == maxReportedDiffLines {
			report.WriteString("... more differing lines omitted\n")
			break
		}
		fmt.Fprintf(&report, "line %d:\n- %s\n+ %s\n", i+1, wantLine, gotLine)
		reported++
	}
	return report.String()
}

func lineOrMissing(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "<missing>"
}

func TestLineDiffReportsOnlyChangedLines(t *testing.T) {
	got := lineDiff("a\nb\nc", "a\nB\nc\nd")
	want := "line 2:\n- b\n+ B\nline 4:\n- <missing>\n+ d\n"
	if got != want {
		t.Fatalf("lineDiff() = %q, want %q", got, want)
	}
}
