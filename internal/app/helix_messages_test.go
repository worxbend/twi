package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// helixScreenCase delivers one Helix failure to a screen and reads back both
// the text the screen stored and the frame it renders.
type helixScreenCase struct {
	name   string
	open   func(h *shellHarness)
	result func(h *shellHarness, err error) tea.Msg
	stored func(h *shellHarness) string
}

func helixScreenCases() []helixScreenCase {
	return []helixScreenCase{
		{
			name:   "stream info",
			open:   func(h *shellHarness) { h.m.activeTab = tabStreamInfo },
			result: func(_ *shellHarness, err error) tea.Msg { return streamInfoLoadedMsg{err: err} },
			stored: func(h *shellHarness) string { return streamInfoLoadError(h.m) },
		},
		{
			name: "stream markers",
			open: func(h *shellHarness) { h.m.activeTab = tabMarkers },
			result: func(_ *shellHarness, err error) tea.Msg {
				return streamMarkersLoadedMsg{err: err}
			},
			stored: func(h *shellHarness) string { return h.m.markers.load.err },
		},
		{
			name:   "clip",
			open:   func(*shellHarness) {},
			result: func(_ *shellHarness, err error) tea.Msg { return clipCreatedMsg{channel: "example", err: err} },
			stored: func(h *shellHarness) string { return h.channel("example").composer.notice.Text },
		},
		{
			name: "category picker",
			open: func(h *shellHarness) { _ = openCategoryPicker(&h.m) },
			result: func(h *shellHarness, err error) tea.Msg {
				return categoryPickerResultsMsg{generation: h.m.overlays.categoryPicker.generation, err: err}
			},
			stored: func(h *shellHarness) string { return h.m.overlays.categoryPicker.err },
		},
		{
			name:   "follow list",
			open:   func(h *shellHarness) { leaderPress(h, leaderChannelPickerRune) },
			result: func(_ *shellHarness, err error) tea.Msg { return followedChannelsResolvedMsg{err: err} },
			stored: func(h *shellHarness) string { return h.m.overlays.channelPicker.err },
		},
	}
}

func newHelixScreenHarness(t *testing.T, c helixScreenCase) *shellHarness {
	t.Helper()
	h := newMockHarness(t, "example", config.Default(), nil)
	h.resize(200, 40)
	c.open(h)
	return h
}

// TestHelixErrorsRenderWithoutCredentials: Helix errors can echo the request,
// and every Helix-facing screen used to print err.Error() as is, so a token
// in that text reached the terminal. The follow list already redacted.
func TestHelixErrorsRenderWithoutCredentials(t *testing.T) {
	const credential = "abc123"
	leaky := fmt.Errorf("helix request failed: token oauth:%s; Authorization: Bearer %s", credential, credential)
	for _, c := range helixScreenCases() {
		t.Run(c.name, func(t *testing.T) {
			h := newHelixScreenHarness(t, c)
			h.send(c.result(h, leaky))

			stored := c.stored(h)
			if !strings.Contains(stored, secret.RedactedSecret) {
				t.Fatalf("stored message = %q, want the redacted error", stored)
			}
			for label, text := range map[string]string{"stored message": stored, "view": h.view()} {
				if strings.Contains(text, credential) {
					t.Fatalf("%s leaks the credential:\n%s", label, text)
				}
			}
		})
	}
}

// TestHelixAuthErrorsUseHelixWording: a credential rejection on a Helix call
// must not borrow the chat connection's IRC login hint.
func TestHelixAuthErrorsUseHelixWording(t *testing.T) {
	rejected := fmt.Errorf("helix request failed: %w", twitch.ErrAuthFailed)
	for _, c := range helixScreenCases() {
		t.Run(c.name, func(t *testing.T) {
			h := newHelixScreenHarness(t, c)
			h.send(c.result(h, rejected))

			stored := c.stored(h)
			if strings.Contains(stored, "IRC") || !strings.Contains(stored, "twi login") {
				t.Fatalf("stored message = %q, want a Helix re-login hint", stored)
			}
		})
	}
}

// TestHelixErrorsWithoutCredentialsKeepTheirText pins that redaction leaves
// an ordinary error's wording alone.
func TestHelixErrorsWithoutCredentialsKeepTheirText(t *testing.T) {
	for _, c := range helixScreenCases() {
		t.Run(c.name, func(t *testing.T) {
			h := newHelixScreenHarness(t, c)
			h.send(c.result(h, errors.New("twitch says no")))

			if stored := c.stored(h); !strings.Contains(stored, "twitch says no") {
				t.Fatalf("stored message = %q, want the error text", stored)
			}
		})
	}
}
