package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/worxbend/twi/internal/privatefs"
)

// keyValueSeparator joins a key and its value in the flat config syntax twi
// writes to files and prints in `twi config show`.
const (
	keyValueSeparator  = " = "
	maxConfigFileBytes = 1 << 20 // 1 MiB
)

// WriteNonSecretFile creates or updates the flat config file with non-secret
// values from cfg. Existing secret keys and unknown lines are preserved
// unchanged, but this function never creates or updates token, refresh-token,
// or client-secret keys.
func WriteNonSecretFile(path string, cfg Config) error {
	order, updates := persistedValues(cfg, func(setting) bool { return true })
	return writeFlatConfigUpdates(path, order, updates)
}

// persistedValues returns the keys of the persisted settings keep selects,
// in settings order, and the file value of each in cfg. The values and their
// order both come from the settings table, so a setting cannot end up in one
// and be missing from the other -- which, with the two written out
// separately, silently dropped it from the file.
func persistedValues(cfg Config, keep func(setting) bool) ([]string, map[string]string) {
	order := make([]string, 0, len(settings))
	updates := make(map[string]string, len(settings))
	for _, s := range settings {
		if !s.persisted || !keep(s) {
			continue
		}
		order = append(order, s.key)
		updates[s.key] = s.format(cfg)
	}
	return order, updates
}

// writeFlatConfigUpdates rewrites the line of each key in updates and
// appends, in order, the keys the file does not have yet. Every other line
// stays as the file has it.
func writeFlatConfigUpdates(path string, order []string, updates map[string]string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("config path is required")
	}
	policy := privatefs.CredentialPolicy()
	existing, err := readExistingConfig(path, policy)
	if err != nil {
		return err
	}

	seen := map[string]bool{}
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(existing))
	scanner.Buffer(make([]byte, 0, min(len(existing), 64*1024)), maxConfigFileBytes)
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

	var missing []string
	for _, key := range order {
		if !seen[key] {
			missing = append(missing, key+keyValueSeparator+updates[key])
		}
	}
	if len(missing) > 0 {
		if len(lines) > 0 && lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
		lines = append(lines, missing...)
	}

	output := strings.Join(lines, "\n")
	if output != "" && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return writeFilePrivate(path, []byte(output))
}

// readExistingConfig reads an existing config file without following symlinks,
// checking its file type on the opened handle and bounding the read to
// maxConfigFileBytes. A missing file returns an empty string without error.
func readExistingConfig(path string, policy privatefs.Policy) (string, error) {
	file, err := privatefs.OpenReadNoFollow(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		if targetErr := policy.CheckReplaceTarget(path); targetErr != nil {
			return "", targetErr
		}
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if err := policy.CheckFileType(info); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConfigFileBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > maxConfigFileBytes {
		return "", fmt.Errorf("%w: config file exceeds %d bytes", privatefs.ErrTooLarge, maxConfigFileBytes)
	}
	return string(data), nil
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

// writeFilePrivate atomically replaces path with data, mode 0600, creating
// its directory 0700 if missing. A config file may hold credentials, so the
// temp file is checked against the credential rule before the rename.
func writeFilePrivate(path string, data []byte) error {
	policy := privatefs.CredentialPolicy()
	if err := policy.CheckReplaceTarget(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return policy.WriteAtomic(context.Background(), path, data, 0o600)
}
