package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

// loginEventCase is one `twi login` run whose exit code, stderr and ordered
// cli.login.* debug events are pinned.
type loginEventCase struct {
	name   string
	setup  func(t *testing.T, r *runner) []string
	code   int
	events []string
	stderr string
}

// T-107b: moving the login flows into internal/credentials must keep every
// step's debug event, its order, its stderr line and its exit code.
func TestLoginEventOrderAndFailureMapping(t *testing.T) {
	t.Parallel()
	for _, tt := range append(browserLoginEventCases(), deviceLoginEventCases()...) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			logPath := filepath.Join(t.TempDir(), "debug.log")
			args := append(tt.setup(t, r), "--config", missingConfig(t), "--debug-log", "--debug-log-path", logPath)

			run := runCLI(t, r, args...)

			if run.code != tt.code || run.stderr != tt.stderr {
				t.Fatalf("exit %d stderr %q, want exit %d stderr %q", run.code, run.stderr, tt.code, tt.stderr)
			}
			if got := loginEvents(t, logPath); !slices.Equal(got, tt.events) {
				t.Fatalf("events %q, want %q", got, tt.events)
			}
		})
	}
}

// browser installs a client, a memory store and a fake browser login.
func browser(t *testing.T, r *runner) *loginFixture {
	withLoginClient(r)
	installMemoryCredentialStore(r)
	return installFakeLogin(t, r)
}

func browserLoginEventCases() []loginEventCase {
	return append(browserSetupEventCases(), browserHandshakeEventCases()...)
}

// browserSetupEventCases cover success and the steps before Twitch is asked.
func browserSetupEventCases() []loginEventCase {
	return []loginEventCase{
		{name: "browser success", code: 0,
			events: []string{"start", "begin_succeeded", "browser_opened", "callback_received", "complete_succeeded", "save_succeeded", "complete"},
			setup: func(t *testing.T, r *runner) []string {
				browser(t, r).flow.QueueComplete(fakeLoginSuccess("access", "refresh"), nil)
				return []string{"login"}
			}},
		{name: "browser config invalid", code: 2, events: []string{"start", "config_invalid"},
			stderr: "validate login config: login requires TWI_TWITCH_CLIENT_SECRET or TWITCH_CLIENT_SECRET; existing env/config token credentials still work for `twi chat`, and saved credentials are used on supported Unix platforms when those sources are empty\n",
			setup: func(_ *testing.T, r *runner) []string {
				setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
				return []string{"login"}
			}},
		{name: "browser store failure", code: 7, events: []string{"start", "storage_failed"},
			stderr: "prepare credential storage: store broken\n",
			setup: func(_ *testing.T, r *runner) []string {
				withLoginClient(r)
				r.newCredentialStore = func() (storage.CredentialStore, error) { return nil, errors.New("store broken") }
				return []string{"login"}
			}},
	}
}

// browserHandshakeEventCases cover each failing OAuth handshake step.
func browserHandshakeEventCases() []loginEventCase {
	return []loginEventCase{
		{name: "browser begin failure", code: 1, events: []string{"start", "begin_failed"},
			stderr: "start login: provider down\n",
			setup: func(t *testing.T, r *runner) []string {
				browser(t, r)
				flow := authtest.NewFakeLoginFlow()
				flow.QueueBegin(auth.LoginChallenge{}, errors.New("provider down"))
				r.newLoginFlow = func() auth.LoginFlow { return flow }
				return []string{"login"}
			}},
		{name: "browser callback unavailable", code: 2, events: []string{"start", "callback_unavailable"},
			stderr: "prepare login callback: port taken\n",
			setup: func(t *testing.T, r *runner) []string {
				browser(t, r)
				r.newLoginCallbackWaiter = func(string, secret.Secret) (loginCallbackWaiter, error) { return nil, errors.New("port taken") }
				return []string{"login"}
			}},
		{name: "browser open failure", code: 1, events: []string{"start", "begin_succeeded", "browser_failed"},
			stderr: "open browser: no browser\n",
			setup: func(t *testing.T, r *runner) []string {
				browser(t, r)
				r.openLoginBrowser = func(context.Context, string) error { return errors.New("no browser") }
				return []string{"login"}
			}},
		{name: "browser callback failure", code: 1, events: []string{"start", "begin_succeeded", "browser_opened", "callback_failed"},
			stderr: "wait for OAuth callback: access_denied\n",
			setup: func(t *testing.T, r *runner) []string {
				browser(t, r).waiter.err = errors.New("access_denied")
				return []string{"login"}
			}},
		{name: "browser complete failure", code: 1, events: []string{"start", "begin_succeeded", "browser_opened", "callback_received", "complete_failed"},
			stderr: "complete login: provider rejected\n",
			setup: func(t *testing.T, r *runner) []string {
				browser(t, r).flow.QueueComplete(auth.LoginResult{}, errors.New("provider rejected"))
				return []string{"login"}
			}},
		{name: "browser save failure", code: 7, events: []string{"start", "begin_succeeded", "browser_opened", "callback_received", "complete_succeeded", "save_failed"},
			stderr: "save credentials: disk full\n",
			setup: func(t *testing.T, r *runner) []string {
				withLoginClient(r)
				installMemoryCredentialStore(r).SetErrors(nil, errors.New("disk full"), nil)
				installFakeLogin(t, r).flow.QueueComplete(fakeLoginSuccess("access", "refresh"), nil)
				return []string{"login"}
			}},
	}
}

func deviceLoginEventCases() []loginEventCase {
	device := func(r *runner, flow auth.DeviceLoginFlow) []string {
		withLoginClient(r)
		installMemoryCredentialStore(r)
		r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return flow }
		return []string{"login", "--device"}
	}
	return []loginEventCase{
		{name: "device success", code: 0,
			events: []string{"start", "begin_succeeded", "complete_succeeded", "save_succeeded", "complete"},
			setup:  func(_ *testing.T, r *runner) []string { return device(r, &deviceLoginStub{}) }},
		{name: "device config invalid", code: 2, events: []string{"start", "config_invalid"},
			stderr: "validate login config: device login requires TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID\n",
			setup:  func(_ *testing.T, _ *runner) []string { return []string{"login", "--device"} }},
		{name: "device store failure", code: 7, events: []string{"start", "storage_failed"},
			stderr: "prepare credential storage: credential store unavailable\n",
			setup: func(_ *testing.T, r *runner) []string {
				args := device(r, &deviceLoginStub{})
				r.newCredentialStore = func() (storage.CredentialStore, error) { return nil, nil }
				return args
			}},
		{name: "device begin failure", code: 1, events: []string{"start", "begin_failed"},
			stderr: "start device login: device endpoint down\n",
			setup:  func(_ *testing.T, r *runner) []string { return device(r, &deviceBeginFailure{}) }},
		{name: "device wait failure", code: 1, events: []string{"start", "begin_succeeded", "complete_failed"},
			stderr: "complete device login: authorization_pending expired\n",
			setup:  func(_ *testing.T, r *runner) []string { return device(r, &deviceWaitFailure{}) }},
		{name: "device save failure", code: 7, events: []string{"start", "begin_succeeded", "complete_succeeded", "save_failed"},
			stderr: "save credentials: disk full\n",
			setup: func(_ *testing.T, r *runner) []string {
				args := device(r, &deviceLoginStub{})
				installMemoryCredentialStore(r).SetErrors(nil, errors.New("disk full"), nil)
				return args
			}},
	}
}

// A device login whose challenge cannot be shown stops with exit 7 after
// begin_succeeded and logs no failure event: the user code is the only way
// to finish, and nothing reached the terminal.
func TestDeviceLoginChallengeWriteFailure(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	withLoginClient(r)
	installMemoryCredentialStore(r)
	r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceLoginStub{} }
	logPath := filepath.Join(t.TempDir(), "debug.log")
	var stderr strings.Builder

	code := r.RunContext(context.Background(), []string{"login", "--device", "--config", missingConfig(t), "--debug-log", "--debug-log-path", logPath}, nil, failingWriter{}, &stderr)

	if code != 7 || stderr.String() != "device login: cannot write authorization challenge\n" {
		t.Fatalf("exit %d stderr %q", code, stderr.String())
	}
	if got, want := loginEvents(t, logPath), []string{"start", "begin_succeeded"}; !slices.Equal(got, want) {
		t.Fatalf("events %q, want %q", got, want)
	}
}

// Successful logins print the same lines in the same order.
func TestLoginSuccessOutput(t *testing.T) {
	t.Parallel()
	browser := newTestRunner(t)
	withLoginClient(browser)
	installMemoryCredentialStore(browser)
	installFakeLogin(t, browser).flow.QueueComplete(fakeLoginSuccess("access", "refresh"), nil)
	device := newTestRunner(t)
	withLoginClient(device)
	installMemoryCredentialStore(device)
	device.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceLoginStub{} }

	browserRun := runCLI(t, browser, "login", "--config", missingConfig(t))
	deviceRun := runCLI(t, device, "login", "--device", "--capability", "chat-read", "--account", "bot", "--config", missingConfig(t))

	const success = "Granted scopes: chat:read, chat:edit\nRefresh token: received\nCredentials saved to the private credential store.\n"
	wantBrowser := "Starting Twitch OAuth login for scopes: chat:read, chat:edit\n" +
		"A browser window will open. Approve the requested scopes, then return to this terminal.\n" +
		"Tokens will be validated, saved privately, and never printed.\n" +
		"Login succeeded for Twitch user: viewer\n" + success +
		"Environment variables and flat config credentials still take precedence when present.\n"
	if browserRun.stdout != wantBrowser {
		t.Fatalf("browser stdout %q, want %q", browserRun.stdout, wantBrowser)
	}
	wantDevice := "Authorize Twitch at https://www.twitch.tv/activate?device-code=USERCODE\nUser code: USERCODE\n" +
		"Requested scopes: chat:read\nWaiting for consent; tokens will be saved privately.\n" +
		"Login succeeded for Twitch user: owner\nGranted scopes: chat:read\nRefresh token: received\n" +
		"Credentials saved to the private credential store.\nSelect these credentials with --account bot.\n"
	if deviceRun.stdout != wantDevice {
		t.Fatalf("device stdout %q, want %q", deviceRun.stdout, wantDevice)
	}
}

// deviceBeginFailure is a device flow whose authorization request fails.
type deviceBeginFailure struct{ deviceLoginStub }

func (*deviceBeginFailure) BeginDevice(context.Context, auth.LoginRequest) (auth.DeviceChallenge, error) {
	return auth.DeviceChallenge{}, errors.New("device endpoint down")
}

// failingWriter rejects every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stdout closed") }

// loginEvents returns the step names of the cli.login.* events in the debug
// log at path, in order.
func loginEvents(t *testing.T, path string) []string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var steps []string
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var entry struct {
			Event string `json:"event"`
		}
		if err := json.Unmarshal(lines.Bytes(), &entry); err != nil {
			t.Fatalf("debug log line %q: %v", lines.Text(), err)
		}
		if step, ok := strings.CutPrefix(entry.Event, "cli.login."); ok {
			steps = append(steps, step)
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return steps
}
