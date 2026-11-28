package config

import (
	"bufio"
	"errors"
	"fmt"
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
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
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
