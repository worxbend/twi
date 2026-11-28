package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

func applyFile(cfg *Config, path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}

	holdsCredential := false
	scanner := bufio.NewScanner(file)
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
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("%s:%d: expected key = value", path, lineNo)
		}
		key = strings.TrimSpace(key)
		value = trimValue(value)
		applyKey(cfg, key, value)
		holdsCredential = holdsCredential || (value != "" && isCredentialKey(key))
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	// A too-open mode is a warning, not an error, so a setup that works today
	// keeps loading while it is told how to fix the mode.
	if holdsCredential && accessibleByGroupOrOther(info.Mode()) {
		cfg.Warnings = append(cfg.Warnings, exposedCredentialFileWarning(path))
	}
	return nil
}

// isCredentialKey reports whether key names a credential setting. Those are
// the settings without a file format, because twi never writes a secret to a
// config file itself.
func isCredentialKey(key string) bool {
	s, ok := settingsByKey[key]
	return ok && s.format == nil
}

func accessibleByGroupOrOther(mode fs.FileMode) bool {
	return mode.Perm()&0o077 != 0
}

func exposedCredentialFileWarning(path string) string {
	displayPath := RedactDisplayValue(path)
	return "config file " + displayPath + " holds credentials but is readable by group/other; run: chmod 600 " + displayPath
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
