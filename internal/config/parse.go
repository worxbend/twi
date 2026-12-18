package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/privatefs"
	"github.com/worxbend/twi/internal/twitch"
)

// readConfigFile opens path (following symlinks to regular files), rejects
// non-regular files, and reads at most maxConfigFileBytes.
func readConfigFile(path string) ([]byte, fs.FileInfo, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("config file %s is not a regular file", RedactDisplayValue(path))
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConfigFileBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxConfigFileBytes {
		return nil, nil, fmt.Errorf("%w: config file %s exceeds %d bytes", privatefs.ErrTooLarge, RedactDisplayValue(path), maxConfigFileBytes)
	}
	return data, info, nil
}

// applyFile applies the config file at path to cfg. A missing file applies
// nothing. A malformed line fails the load, and so does an array that does
// not close on its own line; a value its setting rejects is returned as a
// Diagnostic instead, and an unrecognized key is ignored, so a config written
// by a newer twi still loads in an older one. A dotted key is ignored too,
// with a warning, because the flat parser cannot tell which setting it means.
func applyFile(cfg *Config, path string) ([]Diagnostic, error) {
	data, info, err := readConfigFile(path)
	if err != nil || info == nil {
		return nil, err
	}

	var diagnostics []Diagnostic
	holdsCredential := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, min(len(data), 64*1024)), maxConfigFileBytes)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		// A TOML "[section]" header is skipped rather than failing the load:
		// the flat parser reads every key/value line the same way regardless
		// of the section it sits under.
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		line = strings.TrimSpace(stripInlineComment(line))
		if line == "" {
			continue
		}
		key, value, err := splitConfigLine(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", RedactDisplayValue(path), lineNo, err)
		}
		if strings.Contains(key, ".") {
			cfg.Warnings = append(cfg.Warnings, dottedKeyWarning(path, lineNo, key))
			continue
		}
		value = trimValue(value)
		if s, known := settingsByKey[key]; known {
			if diagnostic, rejected := applySetting(cfg, s, value, fileSource(path, lineNo)); rejected {
				diagnostics = append(diagnostics, diagnostic)
			}
		}
		holdsCredential = holdsCredential || (value != "" && isCredentialKey(key))
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	// A too-open mode is a warning, not an error, so a setup that works today
	// keeps loading while it is told how to fix the mode.
	if holdsCredential && privatefs.GroupOrOtherReadable(info.Mode()) {
		cfg.Warnings = append(cfg.Warnings, exposedCredentialFileWarning(path))
	}
	return diagnostics, nil
}

// isCredentialKey reports whether key names a credential setting. Those are
// the settings without a file format, because twi never writes a secret to a
// config file itself.
func isCredentialKey(key string) bool {
	s, ok := settingsByKey[key]
	return ok && s.format == nil
}

func exposedCredentialFileWarning(path string) string {
	displayPath := RedactDisplayValue(path)
	return "config file " + displayPath + " holds credentials but is readable by group/other; run: chmod 600 " + displayPath
}

// splitConfigLine splits a "key = value" line, comment already stripped, at
// its first "=". It rejects a value that opens an array with no closing
// bracket on the line: the first line of a multi-line TOML array, which the
// flat parser cannot read.
func splitConfigLine(line string) (key, value string, err error) {
	key, value, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", errors.New("expected key = value")
	}
	if raw := strings.TrimSpace(value); strings.HasPrefix(raw, "[") && !strings.Contains(raw, "]") {
		return "", "", errors.New("multi-line arrays are not supported; write the list on one line")
	}
	return strings.TrimSpace(key), value, nil
}

// dottedKeyWarning names a dotted key, such as "twitch.username", which the
// flat parser ignores. The key is quoted so a control byte in it cannot reach
// the terminal.
func dottedKeyWarning(path string, line int, key string) string {
	return fileSource(path, line) + ": " + quote(RedactDisplayValue(key)) +
		": nested/dotted keys are not supported; the line is ignored"
}

// stripInlineComment removes a trailing "# ..." comment, but only when the
// "#" sits outside quotes -- inside a quoted value it is data, so a channel
// written "#beta" in quotes keeps its hash. Inside double quotes the byte
// after a backslash is skipped, because quote writes escaped values with
// strconv.Quote: without that, the `\"` in `"a\" # not a comment"` would
// close the quote early and the real comment marker would cut the value.
func stripInlineComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			return line[:i]
		}
	}
	return line
}

// trimValue reads a raw value: a quoted one is unquoted, and an unquoted
// one-line array loses its brackets. Only an unquoted value is an array, so
// a string written "[x]" -- as quote writes the value [x] -- keeps its
// brackets.
func trimValue(value string) string {
	value = strings.TrimSpace(value)
	if isQuoted(value) {
		return trimQuotePair(value)
	}
	return trimBracketPair(value)
}

// trimBracketPair removes one surrounding "[" and "]" pair, if value has
// both.
func trimBracketPair(value string) string {
	if inner, ok := strings.CutPrefix(value, "["); ok {
		if trimmed, ok := strings.CutSuffix(inner, "]"); ok {
			return trimmed
		}
	}
	return value
}

// isQuoted reports whether value is wrapped in one matching pair of single
// or double quotes.
func isQuoted(value string) bool {
	if len(value) < 2 {
		return false
	}
	first, last := value[0], value[len(value)-1]
	return first == last && (first == '"' || first == '\'')
}

// trimQuotePair removes one matching pair of surrounding quotes, and only
// one: a value written '"quoted"' keeps its inner quotes, which are part of
// the value itself. A double-quoted value is unescaped the way quote wrote
// it (strconv.Quote), so a value containing a quote or a backslash survives a
// WriteNonSecretFile round trip; a value that fails to unquote -- say, a
// hand-written one with a lone backslash -- falls back to the raw strip.
func trimQuotePair(value string) string {
	if !isQuoted(value) {
		return value
	}
	if value[0] == '"' {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
	}
	return value[1 : len(value)-1]
}

// splitList reads a list of channels. It drops one pair of brackets around
// the list, which trimValue keeps on a quoted value: a channel name cannot
// hold a bracket, so default_channels = "[alpha, beta]" means alpha and beta,
// quoted or not.
func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := splitListItems(trimBracketPair(value))
	for i := range parts {
		parts[i] = trimQuotePair(strings.TrimSpace(parts[i]))
	}
	return normalizeChannels(parts)
}

// splitListItems splits on the commas that separate items, not the ones
// inside a quoted item: ["a, b", "c"] is two channels, not three. As in
// stripInlineComment, the byte after a backslash inside double quotes is
// data, not syntax.
func splitListItems(value string) []string {
	var parts []string
	start := 0
	var quote byte
	for i := 0; i < len(value); i++ {
		switch c := value[i]; {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ',':
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	return append(parts, value[start:])
}

// normalizeChannels defers to the shared rule in internal/twitch so that a
// channel name means the same thing here, in the UI and on the IRC wire. This
// package used to trim the "#" before the surrounding whitespace, which left
// the "#" in place for a value like " #beta" -- the second entry of a config
// line written `channels = alpha, #beta`.
func normalizeChannels(values []string) []string {
	return twitch.NormalizeChannels(values)
}

// Channels is the one validation of the configured selection. Callers pass
// the result to typed boundaries; they do not parse DefaultChannels again.
// Repeats stay, because capture counts the configured list toward the join
// cap. The stored strings keep the spelling a rewrite writes back.
func (s ChatSettings) Channels() ([]twitch.Channel, error) {
	channels := make([]twitch.Channel, 0, len(s.DefaultChannels))
	for _, value := range s.DefaultChannels {
		channel, err := twitch.ParseChannel(value)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, nil
}

func quote(value string) string {
	return strconv.Quote(value)
}
