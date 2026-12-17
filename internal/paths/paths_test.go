package paths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func fakeEnv(goos string, vars map[string]string) Env {
	return Env{
		GOOS: goos,
		LookupEnv: func(key string) (string, bool) {
			value, ok := vars[key]
			return value, ok
		},
		UserHomeDir: func() (string, error) {
			if home := vars["HOME"]; home != "" {
				return home, nil
			}
			return "", errors.New("$HOME is not defined")
		},
	}
}

var resolvers = []struct {
	name    string
	resolve func(Env) (string, error)
}{
	{"ConfigFile", Env.ConfigFile},
	{"CacheDir", Env.CacheDir},
	{"StateDir", Env.StateDir},
	{"HistoryDB", Env.HistoryDB},
	{"CredentialFile", Env.CredentialFile},
	{"AccountsDir", Env.AccountsDir},
}

// outcome renders a resolver result as the path, or "error: <text>" so path
// and error text are both pinned byte for byte.
func outcome(path string, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	return path
}

type envPathResolutionCase struct {
	name string
	goos string
	vars map[string]string
	want map[string]string
}

var envPathResolutionCases = []envPathResolutionCase{
	{
		name: "linux home only",
		goos: "linux",
		vars: map[string]string{"HOME": "/home/u"},
		want: map[string]string{
			"ConfigFile":     "/home/u/.config/twi/config.toml",
			"CacheDir":       "/home/u/.cache/twi",
			"StateDir":       "/home/u/.local/state/twi",
			"HistoryDB":      "/home/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "/home/u/.config/twi/credentials.json",
			"AccountsDir":    "/home/u/.config/twi/accounts",
		},
	},
	{
		name: "linux xdg overrides home",
		goos: "linux",
		vars: map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/xc", "XDG_CACHE_HOME": "/xk", "XDG_STATE_HOME": "/xs"},
		want: map[string]string{
			"ConfigFile":     "/xc/twi/config.toml",
			"CacheDir":       "/xk/twi",
			"StateDir":       "/xs/twi",
			"HistoryDB":      "/xs/twi/history.sqlite3",
			"CredentialFile": "/xc/twi/credentials.json",
			"AccountsDir":    "/xc/twi/accounts",
		},
	},
	{
		name: "linux xdg without home",
		goos: "linux",
		vars: map[string]string{"XDG_CONFIG_HOME": "/xc", "XDG_CACHE_HOME": "/xk", "XDG_STATE_HOME": "/xs"},
		want: map[string]string{
			"ConfigFile":     "/xc/twi/config.toml",
			"CacheDir":       "/xk/twi",
			"StateDir":       "/xs/twi",
			"HistoryDB":      "/xs/twi/history.sqlite3",
			"CredentialFile": "/xc/twi/credentials.json",
			"AccountsDir":    "/xc/twi/accounts",
		},
	},
	{
		name: "linux empty xdg falls back to home",
		goos: "linux",
		vars: map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "", "XDG_CACHE_HOME": "", "XDG_STATE_HOME": ""},
		want: map[string]string{
			"ConfigFile":     "/home/u/.config/twi/config.toml",
			"CacheDir":       "/home/u/.cache/twi",
			"StateDir":       "/home/u/.local/state/twi",
			"HistoryDB":      "/home/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "/home/u/.config/twi/credentials.json",
			"AccountsDir":    "/home/u/.config/twi/accounts",
		},
	},
	{
		name: "linux nothing set",
		goos: "linux",
		vars: map[string]string{},
		want: map[string]string{
			"ConfigFile":     "error: neither $XDG_CONFIG_HOME nor $HOME are defined",
			"CacheDir":       "error: neither $XDG_CACHE_HOME nor $HOME are defined",
			"StateDir":       "error: $HOME is not defined",
			"HistoryDB":      "error: $HOME is not defined",
			"CredentialFile": "error: neither $XDG_CONFIG_HOME nor $HOME are defined",
			"AccountsDir":    "error: neither $XDG_CONFIG_HOME nor $HOME are defined",
		},
	},
	{
		name: "linux relative xdg rejected except state",
		goos: "linux",
		vars: map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "rel", "XDG_CACHE_HOME": "rel", "XDG_STATE_HOME": "relstate"},
		want: map[string]string{
			"ConfigFile":     "error: path in $XDG_CONFIG_HOME is relative",
			"CacheDir":       "error: path in $XDG_CACHE_HOME is relative",
			"StateDir":       "relstate/twi",
			"HistoryDB":      "relstate/twi/history.sqlite3",
			"CredentialFile": "error: path in $XDG_CONFIG_HOME is relative",
			"AccountsDir":    "error: path in $XDG_CONFIG_HOME is relative",
		},
	},
	{
		name: "linux trailing slashes are cleaned",
		goos: "linux",
		vars: map[string]string{"HOME": "/home/u/", "XDG_STATE_HOME": "/xs/"},
		want: map[string]string{
			"ConfigFile":     "/home/u/.config/twi/config.toml",
			"CacheDir":       "/home/u/.cache/twi",
			"StateDir":       "/xs/twi",
			"HistoryDB":      "/xs/twi/history.sqlite3",
			"CredentialFile": "/home/u/.config/twi/credentials.json",
			"AccountsDir":    "/home/u/.config/twi/accounts",
		},
	},
	{
		name: "darwin uses Library and keeps xdg state",
		goos: "darwin",
		vars: map[string]string{"HOME": "/Users/u", "XDG_CONFIG_HOME": "/xc", "XDG_CACHE_HOME": "/xk"},
		want: map[string]string{
			"ConfigFile":     "/Users/u/Library/Application Support/twi/config.toml",
			"CacheDir":       "/Users/u/Library/Caches/twi",
			"StateDir":       "/Users/u/.local/state/twi",
			"HistoryDB":      "/Users/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "/Users/u/Library/Application Support/twi/credentials.json",
			"AccountsDir":    "/Users/u/Library/Application Support/twi/accounts",
		},
	},
	{
		name: "darwin honours XDG_STATE_HOME",
		goos: "darwin",
		vars: map[string]string{"HOME": "/Users/u", "XDG_STATE_HOME": "/xs"},
		want: map[string]string{
			"ConfigFile":     "/Users/u/Library/Application Support/twi/config.toml",
			"CacheDir":       "/Users/u/Library/Caches/twi",
			"StateDir":       "/xs/twi",
			"HistoryDB":      "/xs/twi/history.sqlite3",
			"CredentialFile": "/Users/u/Library/Application Support/twi/credentials.json",
			"AccountsDir":    "/Users/u/Library/Application Support/twi/accounts",
		},
	},
	{
		name: "darwin without home",
		goos: "darwin",
		vars: map[string]string{"XDG_CONFIG_HOME": "/xc"},
		want: map[string]string{
			"ConfigFile":     "error: $HOME is not defined",
			"CacheDir":       "error: $HOME is not defined",
			"StateDir":       "error: $HOME is not defined",
			"HistoryDB":      "error: $HOME is not defined",
			"CredentialFile": "error: $HOME is not defined",
			"AccountsDir":    "error: $HOME is not defined",
		},
	},
	{
		name: "windows uses AppData and LocalAppData",
		goos: "windows",
		vars: map[string]string{"HOME": "/home/u", "AppData": "/roaming", "LocalAppData": "/local"},
		want: map[string]string{
			"ConfigFile":     "/roaming/twi/config.toml",
			"CacheDir":       "/local/twi",
			"StateDir":       "/home/u/.local/state/twi",
			"HistoryDB":      "/home/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "/roaming/twi/credentials.json",
			"AccountsDir":    "/roaming/twi/accounts",
		},
	},
	{
		name: "windows without AppData",
		goos: "windows",
		vars: map[string]string{"HOME": "/home/u"},
		want: map[string]string{
			"ConfigFile":     "error: %AppData% is not defined",
			"CacheDir":       "error: %LocalAppData% is not defined",
			"StateDir":       "/home/u/.local/state/twi",
			"HistoryDB":      "/home/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "error: %AppData% is not defined",
			"AccountsDir":    "error: %AppData% is not defined",
		},
	},
	{
		name: "plan9 uses home lib",
		goos: "plan9",
		vars: map[string]string{"HOME": "/home/u", "home": "/usr/u"},
		want: map[string]string{
			"ConfigFile":     "/usr/u/lib/twi/config.toml",
			"CacheDir":       "/usr/u/lib/cache/twi",
			"StateDir":       "/home/u/.local/state/twi",
			"HistoryDB":      "/home/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "/usr/u/lib/twi/credentials.json",
			"AccountsDir":    "/usr/u/lib/twi/accounts",
		},
	},
	{
		name: "plan9 without home",
		goos: "plan9",
		vars: map[string]string{"HOME": "/home/u"},
		want: map[string]string{
			"ConfigFile":     "error: $home is not defined",
			"CacheDir":       "error: $home is not defined",
			"StateDir":       "/home/u/.local/state/twi",
			"HistoryDB":      "/home/u/.local/state/twi/history.sqlite3",
			"CredentialFile": "error: $home is not defined",
			"AccountsDir":    "error: $home is not defined",
		},
	},
}

// Expected values are the outputs of config.DefaultPath, config.DefaultCacheDir,
// history.DefaultPath, storage.DefaultCredentialFilePath, the storage accounts
// directory and the sendquota state roots before T-011 moved them here. Non-Linux
// rows follow os.UserConfigDir and os.UserCacheDir.
func TestEnvResolvesTodaysPaths(t *testing.T) {
	t.Parallel()
	for _, tt := range envPathResolutionCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := fakeEnv(tt.goos, tt.vars)
			for _, r := range resolvers {
				if got := outcome(r.resolve(env)); got != tt.want[r.name] {
					t.Errorf("%s() = %q, want %q", r.name, got, tt.want[r.name])
				}
			}
		})
	}
}

// legacyStateDir is the XDG state resolution that history and sendquota each
// copied before T-011, kept verbatim as the oracle for StateDir.
func legacyStateDir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "twi"), nil
}

func joinOutcome(base func() (string, error), elem ...string) string {
	dir, err := base()
	if err != nil {
		return outcome("", err)
	}
	return filepath.Join(append([]string{dir}, elem...)...)
}

// TestSystemMatchesStdlibOnHost pins System() against the stdlib calls the
// old functions made, on whatever OS runs the test.
func TestSystemMatchesStdlibOnHost(t *testing.T) {
	scenarios := []struct {
		name string
		vars map[string]string
	}{
		{"home only", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "", "XDG_CACHE_HOME": "", "XDG_STATE_HOME": ""}},
		{"xdg set", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/xc", "XDG_CACHE_HOME": "/xk", "XDG_STATE_HOME": "/xs"}},
		{"relative xdg", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "rel", "XDG_CACHE_HOME": "rel", "XDG_STATE_HOME": "rel"}},
		{"no home", map[string]string{"HOME": "", "XDG_CONFIG_HOME": "", "XDG_CACHE_HOME": "", "XDG_STATE_HOME": ""}},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			for key, value := range sc.vars {
				t.Setenv(key, value)
			}
			want := map[string]string{
				"ConfigFile":     joinOutcome(os.UserConfigDir, "twi", "config.toml"),
				"CacheDir":       joinOutcome(os.UserCacheDir, "twi"),
				"StateDir":       outcome(legacyStateDir()),
				"HistoryDB":      joinOutcome(legacyStateDir, "history.sqlite3"),
				"CredentialFile": joinOutcome(os.UserConfigDir, "twi", "credentials.json"),
				"AccountsDir":    joinOutcome(os.UserConfigDir, "twi", "accounts"),
			}
			for name, env := range map[string]Env{"System": System(), "FromEnviron": FromEnviron(os.Environ())} {
				for _, r := range resolvers {
					if got := outcome(r.resolve(env)); got != want[r.name] {
						t.Errorf("%s: %s() = %q, want %q", name, r.name, got, want[r.name])
					}
				}
			}
		})
	}
}

func TestOrSystemKeepsAnInjectedEnv(t *testing.T) {
	t.Parallel()
	injected := FromEnviron([]string{"XDG_STATE_HOME=/injected"})
	if got := outcome(injected.OrSystem().StateDir()); got != "/injected/twi" {
		t.Errorf("OrSystem().StateDir() = %q, want the injected state dir", got)
	}
	if (Env{}).OrSystem().LookupEnv == nil {
		t.Error("the zero Env did not fall back to the running process's")
	}
}

func TestFromEnvironLaterEntryWins(t *testing.T) {
	t.Parallel()
	env := FromEnviron([]string{"XDG_CONFIG_HOME=/first", "XDG_CONFIG_HOME=/xc", "NOT_AN_ENTRY"})
	env.GOOS = "linux"
	if got := outcome(env.ConfigFile()); got != "/xc/twi/config.toml" {
		t.Errorf("ConfigFile() = %q, want the later XDG_CONFIG_HOME", got)
	}
	if _, ok := env.LookupEnv("NOT_AN_ENTRY"); ok {
		t.Error(`LookupEnv found an entry without "="`)
	}
}

func TestFromEnvironHomeDirMirrorsUserHomeDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		goos    string
		environ []string
		want    string
	}{
		{"linux", []string{"HOME=/home/u"}, "/home/u"},
		{"linux", []string{"HOME="}, "error: $HOME is not defined"},
		{"windows", []string{`USERPROFILE=C:\Users\u`, "HOME=/ignored"}, `C:\Users\u`},
		{"windows", nil, "error: %userprofile% is not defined"},
		{"plan9", []string{"home=/usr/u"}, "/usr/u"},
		{"android", nil, "/sdcard"},
		{"ios", nil, "/"},
	}
	for _, tt := range tests {
		env := FromEnviron(tt.environ)
		env.GOOS = tt.goos
		if got := outcome(env.homeDir()); got != tt.want {
			t.Errorf("%s homeDir(%q) = %q, want %q", tt.goos, tt.environ, got, tt.want)
		}
	}
}

func TestFromEnvironStateDirAndHistoryDBObserveMutatedGOOS(t *testing.T) {
	t.Parallel()
	env := FromEnviron([]string{"USERPROFILE=/users/win", "home=/usr/p9"})
	tests := []struct {
		goos      string
		wantState string
		wantDB    string
	}{
		{"windows", filepath.Join("/users/win", ".local", "state", "twi"), filepath.Join("/users/win", ".local", "state", "twi", "history.sqlite3")},
		{"plan9", filepath.Join("/usr/p9", ".local", "state", "twi"), filepath.Join("/usr/p9", ".local", "state", "twi", "history.sqlite3")},
		{"android", filepath.Join("/sdcard", ".local", "state", "twi"), filepath.Join("/sdcard", ".local", "state", "twi", "history.sqlite3")},
	}
	for _, tt := range tests {
		env.GOOS = tt.goos
		if got := outcome(env.StateDir()); got != tt.wantState {
			t.Errorf("%s StateDir() = %q, want %q", tt.goos, got, tt.wantState)
		}
		if got := outcome(env.HistoryDB()); got != tt.wantDB {
			t.Errorf("%s HistoryDB() = %q, want %q", tt.goos, got, tt.wantDB)
		}
	}
}

func TestZeroAndPartialEnvNeverPanic(t *testing.T) {
	t.Parallel()
	emptyLookup := func(string) (string, bool) { return "", false }
	envs := []struct {
		name string
		env  Env
	}{
		{"zero", Env{}},
		{"goos only", Env{GOOS: "windows"}},
		{"lookup only", Env{LookupEnv: emptyLookup}},
	}
	for _, tc := range envs {
		for _, r := range resolvers {
			if _, err := r.resolve(tc.env); err == nil {
				t.Errorf("%s %s() = nil error, want error for missing env vars", tc.name, r.name)
			}
		}
	}
	partial := Env{LookupEnv: emptyLookup}.OrSystem()
	if partial.GOOS != runtime.GOOS {
		t.Errorf("OrSystem() GOOS = %q, want %q", partial.GOOS, runtime.GOOS)
	}
	if (Env{GOOS: "windows"}).OrSystem().LookupEnv == nil {
		t.Error("OrSystem() with nil LookupEnv did not fall back to System()")
	}
}
