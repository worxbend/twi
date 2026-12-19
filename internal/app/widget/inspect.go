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
func InspectEmptyLines() []FormLine {
	return FormLines(FormQuiet,
		" No message selected.",
		" Select with up/down or click a message, then press i.",
	)
}

// InspectFields is the redacted diagnostic view of message and its parked
// rawTags, one field per row of the inspect pane's table, at most limit of
// them: every field takes a row at least, so a table limit-1 rows tall
// draws no more than that and needs one past it only to know it was cut;
// redacting the rest would be wasted. Every value returned has been
// through RedactDiagnosticText.
func InspectFields(message twitch.ChatMessage, rawTags map[string]string, limit int) []Field {
	fields := make([]Field, 0, 8)
	fields = append(fields,
		Field{"message", inspectMessageValue(message)},
		Field{"author", inspectAuthorValue(message)},
		Field{"badges", inspectBadgesValue(message.Badges)},
		Field{"raw tags", inspectRawTagsValue(rawTags)},
	)
	if message.Reply != nil {
		fields = append(fields, Field{"reply", inspectReplyValue(message.Reply)})
	}
	if len(message.Fragments) > 0 {
		fields = append(fields, Field{"fragments", inspectFragmentsValue(message.Fragments)})
	}
	if len(message.Emotes) > 0 {
		fields = append(fields, Field{"emotes", inspectEmotesValue(message.Emotes)})
	}
	if strings.TrimSpace(message.Text) != "" {
		fields = append(fields, Field{"text", compactDiagnosticText(message.Text)})
	}
	if link, ok := FirstMessageURL(message); ok {
		fields = append(fields, Field{"link", link})
	}
	fields = fields[:min(len(fields), max(limit, 0))]
	for i := range fields {
		fields[i].Value = RedactDiagnosticText(fields[i].Value)
	}
	return fields
}

// InspectLines lays fields out as the inspect pane's table, width cells
// wide and at most height rows. A table cut short at the bottom ends its
// last row with Ellipsis.
func InspectLines(fields []Field, width, height int) []FormLine {
	if height <= 0 {
		return nil
	}
	lines := FieldRows(fields, -1, width)
	if len(lines) <= height {
		return lines
	}
	lines = lines[:height]
	last := &lines[height-1]
	last.Text = Cut(last.Text+Ellipsis, max(width-termtext.Width(last.Key), 0))
	return lines
}

// inspectMessageValue formats the message header diagnostics with redacted
// wire fields.
func inspectMessageValue(message twitch.ChatMessage) string {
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
	return strings.Join(parts, " ")
}

// inspectAuthorValue formats the author diagnostics with redacted display,
// login, id and color.
func inspectAuthorValue(message twitch.ChatMessage) string {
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
	return strings.Join(parts, " ")
}

// inspectBadgesValue formats the message badge diagnostics with every wire
// field sanitized and asset URLs omitted.
func inspectBadgesValue(badges []twitch.Badge) string {
	if len(badges) == 0 {
		return "none"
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
	return strings.Join(parts, ", ")
}

// inspectRawTagsValue formats sorted raw IRC tags with sensitive keys masked
// and all keys and values stripped of terminal controls and credentials.
func inspectRawTagsValue(tags map[string]string) string {
	if len(tags) == 0 {
		return "none"
	}
	keys := slices.Sorted(maps.Keys(tags))
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, safeDiagnosticKey(key)+"="+redactDiagnosticValue(key, tags[key]))
	}
	return strings.Join(parts, "; ")
}

// inspectReplyValue formats reply parent metadata with redacted wire values.
func inspectReplyValue(reply *twitch.Reply) string {
	if reply == nil {
		return "none"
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
	return strings.Join(parts, " ")
}

// inspectFragmentsValue formats parsed message fragments and their asset refs.
func inspectFragmentsValue(fragments []twitch.MessageFragment) string {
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
	return strings.Join(parts, ", ")
}

// inspectEmotesValue formats emote spans and asset refs with redacted wire data.
func inspectEmotesValue(emotes []twitch.Emote) string {
	parts := make([]string, 0, len(emotes))
	for _, emote := range emotes {
		label := fmt.Sprintf("%s/%s[%d:%d]", safeDiagnosticValue(emote.Name), safeDiagnosticValue(emote.ID), emote.Start, emote.End)
		if emote.Ref.Kind != "" || emote.Ref.ID != "" {
			label += inspectRefPrefix + inspectAssetRef(emote.Ref)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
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
