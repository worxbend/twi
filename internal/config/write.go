package config

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// keyValueSeparator joins a key and its value in the flat config syntax twi
// writes to files and prints in `twi config show`.
const keyValueSeparator = " = "

// WriteNonSecretFile creates or updates the flat config file with non-secret
// values from cfg. Existing secret keys and unknown lines are preserved
// unchanged, but this function never creates or updates token, refresh-token,
// or client-secret keys.
func WriteNonSecretFile(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("config path is required")
	}
	// The values and their order both come from the settings table, so a
	// setting cannot end up in one and be missing from the other -- which,
	// with the two written out separately, silently dropped it from the
	// file.
	order := make([]string, 0, len(settings))
	updates := make(map[string]string, len(settings))
	for _, s := range settings {
		if !s.persisted {
			continue
		}
		order = append(order, s.key)
		updates[s.key] = s.format(cfg)
	}
	return writeFlatConfigUpdates(path, order, updates)
}

func writeFlatConfigUpdates(path string, order []string, updates map[string]string) error {
	var existing string
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		existing = string(data)
	case errors.Is(err, os.ErrNotExist):
	default:
		return err
	}

	seen := map[string]bool{}
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(existing))
	for scanner.Scan() {
		line := scanner.Text()
		if key, ok := configLineKey(line); ok {
			if value, exists := updates[key]; exists {
				lines = append(lines, key+keyValueSeparator+value)
				seen[key] = true
				continue
			}
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return err
	}

	if len(lines) > 0 {
		lines = append(lines, "")
	}
	for _, key := range order {
		if !seen[key] {
			lines = append(lines, key+keyValueSeparator+updates[key])
		}
	}

	output := strings.Join(lines, "\n")
	if output != "" && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return writeFilePrivate(path, []byte(output))
}

func configLineKey(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	key, _, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	return key, true
}

func writeFilePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
