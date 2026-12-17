// Package paths resolves twi's config, cache and state locations from an
// injectable process environment, so every caller shares one convention and
// tests never need the real home directory.
package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const appDir = "twi"

// Env is the slice of the process environment the resolvers read.
type Env struct {
	GOOS        string
	LookupEnv   func(key string) (string, bool)
	UserHomeDir func() (string, error)
}

// System returns the environment of the running process.
func System() Env {
	return Env{GOOS: runtime.GOOS, LookupEnv: os.LookupEnv, UserHomeDir: os.UserHomeDir}
}

// OrSystem is e, or the running process's environment when e has no LookupEnv,
// so a caller's zero-value config keeps working without one. An empty GOOS
// defaults to runtime.GOOS.
func (e Env) OrSystem() Env {
	if e.LookupEnv == nil {
		return System()
	}
	if e.GOOS == "" {
		e.GOOS = runtime.GOOS
	}
	return e
}

// FromEnviron is the environment that environ describes, a KEY=value list in
// the form os.Environ returns, so a caller can resolve paths for an injected
// environment instead of the running process. A later entry for the same key
// wins, as it does in exec.Cmd.Env.
//
// shortcut: keys match case-sensitively, unlike os.Getenv on Windows; fold
// case here if Windows becomes a release target.
func FromEnviron(environ []string) Env {
	vars := make(map[string]string, len(environ))
	for _, entry := range environ {
		if key, value, ok := strings.Cut(entry, "="); ok {
			vars[key] = value
		}
	}
	return Env{
		GOOS: runtime.GOOS,
		LookupEnv: func(key string) (string, bool) {
			value, ok := vars[key]
			return value, ok
		},
	}
}

// ConfigFile is the flat config file, <user config dir>/twi/config.toml.
func (e Env) ConfigFile() (string, error) { return e.appConfigPath("config.toml") }

// CredentialFile is the fallback credential file, <user config dir>/twi/credentials.json.
func (e Env) CredentialFile() (string, error) { return e.appConfigPath("credentials.json") }

// AccountsDir holds named account credential files, <user config dir>/twi/accounts.
func (e Env) AccountsDir() (string, error) { return e.appConfigPath("accounts") }

// CacheDir is the public asset and debug cache, <user cache dir>/twi.
func (e Env) CacheDir() (string, error) {
	dir, err := e.userDir(cacheBase)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appDir), nil
}

// StateDir is $XDG_STATE_HOME/twi, or ~/.local/state/twi on every OS. Unlike
// the config and cache dirs, a relative $XDG_STATE_HOME is accepted as is.
func (e Env) StateDir() (string, error) {
	base := e.getenv("XDG_STATE_HOME")
	if base == "" {
		var (
			home string
			err  error
		)
		if e.UserHomeDir != nil {
			home, err = e.UserHomeDir()
		} else {
			home, err = e.homeDir()
		}
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, appDir), nil
}

// HistoryDB is the local SQLite history file inside StateDir.
func (e Env) HistoryDB() (string, error) {
	dir, err := e.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "history.sqlite3"), nil
}

func (e Env) appConfigPath(name string) (string, error) {
	dir, err := e.userDir(configBase)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appDir, name), nil
}

// platformBase names the per-OS inputs of one stdlib user directory.
type platformBase struct {
	windowsVar   string
	darwinSuffix string
	plan9Suffix  string
	xdgVar       string
	unixSuffix   string
}

var (
	configBase = platformBase{windowsVar: "AppData", darwinSuffix: "/Library/Application Support", plan9Suffix: "/lib", xdgVar: "XDG_CONFIG_HOME", unixSuffix: "/.config"}
	cacheBase  = platformBase{windowsVar: "LocalAppData", darwinSuffix: "/Library/Caches", plan9Suffix: "/lib/cache", xdgVar: "XDG_CACHE_HOME", unixSuffix: "/.cache"}
)

// userDir mirrors os.UserConfigDir and os.UserCacheDir branch for branch, error
// text included, but reads e instead of the process environment.
func (e Env) userDir(base platformBase) (string, error) {
	switch e.GOOS {
	case "windows":
		return e.requiredDir(base.windowsVar, "%"+base.windowsVar+"%", "")
	case "darwin", "ios":
		return e.requiredDir("HOME", "$HOME", base.darwinSuffix)
	case "plan9":
		return e.requiredDir("home", "$home", base.plan9Suffix)
	default:
		return e.xdgDir(base.xdgVar, base.unixSuffix)
	}
}

func (e Env) requiredDir(key, label, suffix string) (string, error) {
	dir := e.getenv(key)
	if dir == "" {
		return "", errors.New(label + " is not defined")
	}
	return dir + suffix, nil
}

func (e Env) xdgDir(key, homeSuffix string) (string, error) {
	dir := e.getenv(key)
	if dir == "" {
		home := e.getenv("HOME")
		if home == "" {
			return "", fmt.Errorf("neither $%s nor $HOME are defined", key)
		}
		return home + homeSuffix, nil
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("path in $%s is relative", key)
	}
	return dir, nil
}

// homeDir mirrors os.UserHomeDir branch for branch, error text included, but
// reads e instead of the process environment.
func (e Env) homeDir() (string, error) {
	key, label := "HOME", "$HOME"
	switch e.GOOS {
	case "windows":
		key, label = "USERPROFILE", "%userprofile%"
	case "plan9":
		key, label = "home", "$home"
	}
	if dir := e.getenv(key); dir != "" {
		return dir, nil
	}
	switch e.GOOS {
	case "android":
		return "/sdcard", nil
	case "ios":
		return "/", nil
	}
	return "", errors.New(label + " is not defined")
}

// getenv treats a set-but-empty variable as unset, like os.Getenv callers do.
func (e Env) getenv(key string) string {
	if e.LookupEnv == nil {
		return ""
	}
	value, _ := e.LookupEnv(key)
	return value
}
