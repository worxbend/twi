package app

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/goldentest"
)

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
	for _, scene := range viewGoldenScenes() {
		t.Run(scene.name, func(t *testing.T) {
			path := filepath.Join("testdata", "views", scene.name+".txt")
			goldentest.Assert(t, path, scene.render(t))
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
		viewGoldenScene{name: "composer-mid-cursor", render: sceneComposerMidCursor},
	)
}

// screenshotHarness wraps the populated screenshot conversation at the
// standard 132x30 screenshot size, grouped layout, claude theme.
func screenshotHarness(t *testing.T) *shellHarness {
	t.Helper()
	return newScreenshotHarness(t, "claude", "grouped", 132, 30)
}

func sceneEmptyChannel(t *testing.T) string {
	h := screenshotHarness(t)
	harnessSeedSettled(h, nil)
	return h.view()
}

func sceneNarrow(t *testing.T) string {
	return newScreenshotHarness(t, "claude", "grouped", 48, 10).view()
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
	h.run(openCategoryPicker(&h.m))
	return h.view()
}

func sceneComposerMidCursor(t *testing.T) string {
	h := screenshotHarness(t)
	focusComposerByKey(h)
	h.setComposer("hello 日本語 \U0001F468\u200D\U0001F469\u200D\U0001F467 chat")
	for range 6 {
		h.press(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	return h.view()
}
