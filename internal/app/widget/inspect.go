package widget

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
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
	// redactedMarker is what twi's diagnostic output prints in place of a
	// credential. internal/secret uses "<redacted>" for the same purpose; the
	// bracket form is what `twi doctor` and `twi config show` have always printed.
	redactedMarker = "[redacted]"
)

var (
	diagnosticRedactor    = secret.NewRedactor().WithPlaceholder(redactedMarker)
	diagnosticKeyReplacer = strings.NewReplacer("-", "", "_", "", ".", "")
)

// InspectEmptyLines formats the placeholder rows shown when the inspect pane
// is open without a selected message.
func InspectEmptyLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	lines := []string{
		" Inspect: no selected message",
		" Select with up/down or click a message, then press i.",
	}
	return fitInspectLines(lines, width, height)
}

// InspectMessageLines formats the redacted diagnostic view of message and its
// parked rawTags, truncated and fitted to width by height.
func InspectMessageLines(message twitch.ChatMessage, rawTags map[string]string, width, height int) []string {
	if height <= 0 {
		return nil
	}
	lines := make([]string, 0, height)
	lines = append(lines,
		" Inspect: selected message",
		InspectMessageLine(message),
		InspectAuthorLine(message),
		InspectBadgesLine(message.Badges),
		InspectRawTagsLine(rawTags),
	)
	if message.Reply != nil {
		lines = append(lines, InspectReplyLine(message.Reply))
	}
	if len(message.Fragments) > 0 {
		lines = append(lines, inspectFragmentsLine(message.Fragments))
	}
	if len(message.Emotes) > 0 {
		lines = append(lines, InspectEmotesLine(message.Emotes))
	}
	if strings.TrimSpace(message.Text) != "" {
		lines = append(lines, "text: "+RedactDiagnosticText(compactDiagnosticText(message.Text)))
	}
	return fitInspectLines(lines, width, height)
}

// fitInspectLines clamps lines to at most height entries, redacts control
// characters and credentials on each line, and fits every line to width cells.
func fitInspectLines(lines []string, width, height int) []string {
	if height <= 0 {
		return nil
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = termtext.Fit(RedactDiagnosticText(lines[i]), width)
	}
	return lines
}

// InspectMessageLine formats the message header diagnostic row with redacted
// wire fields.
func InspectMessageLine(message twitch.ChatMessage) string {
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

// InspectAuthorLine formats the author diagnostic row with redacted display,
// login, id, color, and avatar resolution state.
func InspectAuthorLine(message twitch.ChatMessage) string {
	parts := []string{
		"display=" + safeDiagnosticValue(inspectAuthorDisplay(message)),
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

// InspectBadgesLine formats the message badge diagnostic row with every wire
// field sanitized and asset URLs omitted.
func InspectBadgesLine(badges []twitch.Badge) string {
	if len(badges) == 0 {
		return "badges: none"
	}
	parts := make([]string, 0, len(badges))
	for _, badge := range badges {
		// safeDiagnosticValue, not cmp.Or: every value on this pane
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

// InspectRawTagsLine formats sorted raw IRC tags with sensitive keys masked
// and all keys and values stripped of terminal controls and credentials.
func InspectRawTagsLine(tags map[string]string) string {
	if len(tags) == 0 {
		return "raw tags: none"
	}
	keys := slices.Sorted(maps.Keys(tags))
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, safeDiagnosticKey(key)+"="+redactDiagnosticValue(key, tags[key]))
	}
	return "raw tags: " + strings.Join(parts, "; ")
}

// InspectReplyLine formats reply parent metadata with redacted wire values.
func InspectReplyLine(reply *twitch.Reply) string {
	if reply == nil {
		return "reply: none"
	}
	parts := []string{
		inspectIDPrefix + safeDiagnosticValue(reply.ParentMessageID),
		"author=" + safeDiagnosticValue(cmp.Or(strings.TrimSpace(reply.ParentAuthor), reply.ParentLogin)),
	}
	if reply.ParentAuthorID != "" {
		parts = append(parts, "author_id="+safeDiagnosticValue(reply.ParentAuthorID))
	}
	if reply.ParentText != "" {
		parts = append(parts, "text="+safeDiagnosticValue(compactDiagnosticText(reply.ParentText)))
	}
	return "reply: " + strings.Join(parts, " ")
}

// inspectFragmentsLine formats parsed message fragments and their asset refs.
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

// InspectEmotesLine formats emote spans and asset refs with redacted wire data.
func InspectEmotesLine(emotes []twitch.Emote) string {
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

// RedactDiagnosticText makes a raw protocol value safe to print.
//
// Two separate hazards, in this order. textsafe.Display removes the control
// characters: the inspect panel is the one view that deliberately shows what
// Twitch actually sent -- raw IRC tags included -- so unlike every other pane
// its input has not been through the normal rendering path, and a tag value is
// whatever the sender put in it. Without this a message could clear the
// screen, move the cursor, or set a scroll region simply by being inspected.
// diagnosticRedactor then removes anything credential-shaped, which matters
// because reply and system tags can quote text the user typed.
func RedactDiagnosticText(value string) string {
	return diagnosticRedactor.Redact(textsafe.Display(value))
}

func inspectAuthorDisplay(message twitch.ChatMessage) string {
	return cmp.Or(message.DisplayName, message.AuthorLogin, inspectUnknownFallback)
}

func inspectAssetRef(ref twitch.AssetRef) string {
	kind := cmp.Or(strings.TrimSpace(string(ref.Kind)), inspectUnknownFallback)
	id := cmp.Or(strings.TrimSpace(ref.ID), inspectUnknownFallback)
	return safeDiagnosticValue(kind + ":" + id)
}

func redactDiagnosticValue(key, value string) string {
	if sensitiveDiagnosticKey(key) {
		return redactedMarker
	}
	return RedactDiagnosticText(value)
}

func safeDiagnosticKey(key string) string {
	return RedactDiagnosticText(key)
}

func safeDiagnosticValue(value string) string {
	return RedactDiagnosticText(cmp.Or(strings.TrimSpace(value), inspectUnknownFallback))
}

func sensitiveDiagnosticKey(key string) bool {
	normalized := diagnosticKeyReplacer.Replace(strings.ToLower(key))
	return strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "token") ||
		normalized == "code" ||
		strings.Contains(normalized, "authorizationcode")
}

func compactDiagnosticText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
