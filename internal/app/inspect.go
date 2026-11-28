package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// inspectIDPrefix labels the id field on the inspect pane's message and
	// reply lines.
	inspectIDPrefix = "id="
	// inspectRefPrefix appends an asset reference to a badge, fragment, or
	// emote label.
	inspectRefPrefix = " ref="
	// inspectUnknownFallback stands in for a diagnostic value that is empty.
	inspectUnknownFallback = "unknown"
)

func (m shellModel) inspectView(layout shellLayout) string {
	return m.renderOverlayPane(overlayPaneSpec{
		icon:          "🔎",
		title:         "Inspect",
		accent:        m.theme.Warning,
		height:        layout.inspectHeight,
		contentHeight: layout.inspectContentHeight,
		framed:        layout.inspectFramed,
		lines: func(width, height int) []string {
			lines := m.inspectLines(width, height)
			for len(lines) < height {
				lines = append(lines, termtext.Fit("", width))
			}
			return lines
		},
	})
}

func (m shellModel) inspectLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	lines := make([]string, 0, height)
	message, ok := m.selectedInspectMessage()
	if !ok {
		lines = append(lines, " Inspect: no selected message")
		lines = append(lines, " Select with up/down or click a message, then press i.")
		return fitInspectLines(lines, width, height)
	}

	lines = append(lines,
		" Inspect: selected message",
		inspectMessageLine(message),
		inspectAuthorLine(message),
		inspectBadgesLine(message.Badges),
		inspectRawTagsLine(message.RawTags),
	)
	if message.Reply != nil {
		lines = append(lines, inspectReplyLine(message.Reply))
	}
	if len(message.Fragments) > 0 {
		lines = append(lines, inspectFragmentsLine(message.Fragments))
	}
	if len(message.Emotes) > 0 {
		lines = append(lines, inspectEmotesLine(message.Emotes))
	}
	if strings.TrimSpace(message.Text) != "" {
		lines = append(lines, "text: "+redactDiagnosticText(compactDiagnosticText(message.Text)))
	}
	return fitInspectLines(lines, width, height)
}

func fitInspectLines(lines []string, width, height int) []string {
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = termtext.Fit(redactDiagnosticText(lines[i]), width)
	}
	return lines
}

func (m shellModel) selectedInspectMessage() (twitch.ChatMessage, bool) {
	selectedID := replyMessageID(m.activeChannelState().replyTo)
	if strings.TrimSpace(selectedID) == "" {
		return twitch.ChatMessage{}, false
	}
	return m.messageByID(selectedID)
}

func (m shellModel) messageByID(id string) (twitch.ChatMessage, bool) {
	active := m.activeChannelState()
	for _, message := range active.messages {
		if message.ID == id {
			return message, true
		}
	}
	for _, message := range active.activeMessages {
		if message.ID == id {
			return message, true
		}
	}
	return twitch.ChatMessage{}, false
}

func inspectMessageLine(message twitch.ChatMessage) string {
	parts := []string{
		inspectIDPrefix + safeDiagnosticValue(message.ID),
		"channel=#" + safeDiagnosticValue(message.Channel),
		"type=" + safeDiagnosticValue(string(message.Type)),
	}
	if !message.Timestamp.IsZero() {
		parts = append(parts, "time="+message.Timestamp.UTC().Format("2006-01-02T15:04:05Z"))
	}
	if message.Deleted {
		parts = append(parts, "deleted=true")
	}
	return "message: " + strings.Join(parts, " ")
}

func inspectAuthorLine(message twitch.ChatMessage) string {
	parts := []string{
		"display=" + safeDiagnosticValue(displayReplyAuthor(message)),
	}
	if message.AuthorLogin != "" {
		parts = append(parts, "login="+safeDiagnosticValue(message.AuthorLogin))
	}
	if message.AuthorID != "" {
		parts = append(parts, inspectIDPrefix+safeDiagnosticValue(message.AuthorID))
	}
	if message.AuthorColor != "" {
		parts = append(parts, "color="+safeDiagnosticValue(message.AuthorColor))
	}
	if message.AvatarURL != "" {
		parts = append(parts, "avatar=resolved")
	}
	return "author: " + strings.Join(parts, " ")
}

func inspectBadgesLine(badges []twitch.Badge) string {
	if len(badges) == 0 {
		return "badges: none"
	}
	parts := make([]string, 0, len(badges))
	for _, badge := range badges {
		// safeDiagnosticValue, not emptyFallback: every value on this pane
		// comes off the wire and has to be sanitized. These two were the
		// only fields reaching the screen unfiltered.
		label := safeDiagnosticValue(badge.SetID) + "/" + safeDiagnosticValue(badge.ID)
		if badge.Info != "" {
			label += "(" + safeDiagnosticValue(badge.Info) + ")"
		}
		if badge.Ref.Kind != "" || badge.Ref.ID != "" {
			label += inspectRefPrefix + inspectAssetRef(badge.Ref)
		}
		parts = append(parts, label)
	}
	return "badges: " + strings.Join(parts, ", ")
}

func inspectRawTagsLine(tags map[string]string) string {
	if len(tags) == 0 {
		return "raw tags: none"
	}
	keys := make([]string, 0, len(tags))
	for key := range tags {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, safeDiagnosticKey(key)+"="+redactDiagnosticValue(key, tags[key]))
	}
	return "raw tags: " + strings.Join(parts, "; ")
}

func inspectReplyLine(reply *twitch.Reply) string {
	if reply == nil {
		return "reply: none"
	}
	parts := []string{
		inspectIDPrefix + safeDiagnosticValue(reply.ParentMessageID),
		"author=" + safeDiagnosticValue(emptyFallback(reply.ParentAuthor, reply.ParentLogin)),
	}
	if reply.ParentAuthorID != "" {
		parts = append(parts, "author_id="+safeDiagnosticValue(reply.ParentAuthorID))
	}
	if reply.ParentText != "" {
		parts = append(parts, "text="+safeDiagnosticValue(compactDiagnosticText(reply.ParentText)))
	}
	return "reply: " + strings.Join(parts, " ")
}

func inspectFragmentsLine(fragments []twitch.MessageFragment) string {
	parts := make([]string, 0, len(fragments))
	for _, fragment := range fragments {
		label := string(fragment.Type)
		if fragment.Text != "" {
			label += "=" + safeDiagnosticValue(compactDiagnosticText(fragment.Text))
		}
		if fragment.Ref.Kind != "" || fragment.Ref.ID != "" {
			label += inspectRefPrefix + inspectAssetRef(fragment.Ref)
		}
		parts = append(parts, label)
	}
	return "fragments: " + strings.Join(parts, ", ")
}

func inspectEmotesLine(emotes []twitch.Emote) string {
	parts := make([]string, 0, len(emotes))
	for _, emote := range emotes {
		label := fmt.Sprintf("%s/%s[%d:%d]", safeDiagnosticValue(emote.Name), safeDiagnosticValue(emote.ID), emote.Start, emote.End)
		if emote.Ref.Kind != "" || emote.Ref.ID != "" {
			label += inspectRefPrefix + inspectAssetRef(emote.Ref)
		}
		parts = append(parts, label)
	}
	return "emotes: " + strings.Join(parts, ", ")
}

func inspectAssetRef(ref twitch.AssetRef) string {
	kind := emptyFallback(string(ref.Kind), inspectUnknownFallback)
	id := emptyFallback(ref.ID, inspectUnknownFallback)
	return safeDiagnosticValue(kind + ":" + id)
}

func redactDiagnosticValue(key, value string) string {
	if sensitiveDiagnosticKey(key) {
		return redactedMarker
	}
	return redactDiagnosticText(value)
}

func safeDiagnosticKey(key string) string {
	return redactDiagnosticText(key)
}

func safeDiagnosticValue(value string) string {
	return redactDiagnosticText(emptyFallback(value, inspectUnknownFallback))
}

// redactedMarker is what twi's diagnostic output prints in place of a
// credential. internal/secret uses "<redacted>" for the same purpose; the
// bracket form is what `twi doctor` and `twi config show` have always printed.
const redactedMarker = "[redacted]"

// redactDiagnosticText makes a raw protocol value safe to print.
//
// Two separate hazards, in this order. textsafe.Display removes the control
// characters: the inspect panel is the one view that deliberately shows what
// Twitch actually sent -- raw IRC tags included -- so unlike every other pane
// its input has not been through the normal rendering path, and a tag value is
// whatever the sender put in it. Without this a message could clear the
// screen, move the cursor, or set a scroll region simply by being inspected.
// redactSensitive then removes anything credential-shaped, which matters
// because reply and system tags can quote text the user typed.
func redactDiagnosticText(value string) string {
	return secret.NewRedactor().WithPlaceholder(redactedMarker).Redact(textsafe.Display(value))
}

func sensitiveDiagnosticKey(key string) bool {
	normalized := strings.ToLower(key)
	normalized = strings.NewReplacer("-", "", "_", "", ".", "").Replace(normalized)
	return strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "token") ||
		normalized == "code" ||
		strings.Contains(normalized, "authorizationcode")
}

func compactDiagnosticText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func emptyFallback(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
