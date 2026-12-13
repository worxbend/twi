package irc

import (
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/worxbend/twi/internal/twitch"
)

var errInvalidChannel = errors.New("invalid Twitch channel")

func normalizeChannels(values []string) []string {
	channels := make([]string, 0, len(values))
	for _, value := range values {
		channel := normalizeChannel(value)
		if channel != "" && !slices.Contains(channels, channel) {
			channels = append(channels, channel)
		}
	}
	return channels
}

// validateWireChannels normalizes every channel in values, dropping blank
// entries and rejecting any non-empty channel containing whitespace or IRC
// parameter separators (spaces, tabs, commas, colons).
func validateWireChannels(values []string) ([]string, error) {
	channels := make([]string, 0, len(values))
	for _, value := range values {
		channel, err := validateWireChannel(value)
		if errors.Is(err, errMissingChannel) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !slices.Contains(channels, channel) {
			channels = append(channels, channel)
		}
	}
	return channels, nil
}

// union returns channels followed by each of more that it lacks, in order.
func union(channels, more []string) []string {
	merged := slices.Clone(channels)
	for _, channel := range more {
		if !slices.Contains(merged, channel) {
			merged = append(merged, channel)
		}
	}
	return merged
}

// normalizeChannel turns a channel name into the form Twitch IRC expects.
// Invalid channels (containing whitespace or IRC parameter separators) return
// the empty string so they cannot reach the wire.
func normalizeChannel(value string) string {
	channel, err := validateWireChannel(value)
	if err != nil {
		return ""
	}
	return channel
}

// validateWireChannel validates and normalizes one IRC channel name.
func validateWireChannel(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if strings.ContainsRune(trimmed, '\t') {
		return "", errInvalidChannel
	}
	cleaned := strings.TrimSpace(stripControlChars(trimmed))
	channel := twitch.ChannelKey(cleaned)
	if channel == "" {
		return "", errMissingChannel
	}
	if hasWireSeparator(channel) {
		return "", errInvalidChannel
	}
	return channel, nil
}

// validateWireUsername strips control characters and rejects usernames
// containing whitespace or IRC parameter separators.
func validateWireUsername(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsRune(trimmed, '\t') {
		return "", errors.New("invalid Twitch username")
	}
	username := strings.TrimSpace(stripControlChars(trimmed))
	if username == "" {
		return "", errors.New("missing Twitch username")
	}
	if hasWireSeparator(username) {
		return "", errors.New("invalid Twitch username")
	}
	return username, nil
}

// validateWireToken strips control characters and rejects OAuth tokens
// containing whitespace or IRC parameter separators. A single leading
// "oauth:" prefix is permitted as required by Twitch IRC PASS framing.
func validateWireToken(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsRune(trimmed, '\t') {
		return "", errors.New("invalid Twitch OAuth token")
	}
	token := strings.TrimSpace(stripControlChars(trimmed))
	if token == "" {
		return "", errors.New("missing Twitch OAuth token")
	}
	body := token
	if strings.HasPrefix(strings.ToLower(token), "oauth:") {
		body = token[len("oauth:"):]
		if body == "" {
			return "", errors.New("missing Twitch OAuth token")
		}
	}
	if hasWireSeparator(body) {
		return "", errors.New("invalid Twitch OAuth token")
	}
	return token, nil
}

// hasWireSeparator reports whether value contains whitespace or an IRC
// parameter separator (space, tab, comma, colon).
func hasWireSeparator(value string) bool {
	for _, r := range value {
		if unicode.IsSpace(r) || r == ',' || r == ':' {
			return true
		}
	}
	return false
}

// stripControlChars removes all Unicode control characters (C0, DEL, and C1)
// from a value before it reaches raw PASS/NICK/JOIN/PART wire writes.
func stripControlChars(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
