package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

const setupUsage = `Usage:
  twi setup [--config path] [--non-interactive] [--username login] [--client-id id] [--channel name]...
            [--enable-mouse bool] [--avatar-mode mode] [--animation-mode mode]
            [--login | --login-dry-run]

Creates or updates the flat config file with non-secret settings: username,
client ID, default channels, avatar mode, mouse mode, and animation mode.

Setup does not ask for or write OAuth tokens, refresh tokens, callback codes,
OAuth state, authorization URLs, or client secrets. Use the login handoff to
save tokens through the private credential store on supported Unix platforms.

Flags:
`

type setupCredentialAction string

const (
	setupCredentialSkip   setupCredentialAction = "skip"
	setupCredentialLogin  setupCredentialAction = "login"
	setupCredentialDryRun setupCredentialAction = "dry-run"
)

// The modes `twi setup` will accept, taken from the packages that own them so
// the prompt cannot offer a set the rest of the program disagrees with.
var (
	setupAvatarModes    = config.AvatarModes()
	setupAnimationModes = animation.Modes()
)

type setupFlagOptions struct {
	cfgPath        string
	nonInteractive bool
	username       optionalTextFlag
	clientID       optionalTextFlag
	channels       channelFlags
	enableMouse    optionalBoolFlag
	avatarMode     enumFlag
	animationMode  enumFlag
	login          bool
	loginDryRun    bool
}

// parseSetupFlags parses the `twi setup` command line. ok is false when the
// caller should return code immediately -- because --help was asked for, or
// because the arguments were rejected.
func parseSetupFlags(args []string, stdout, stderr io.Writer) (opts setupFlagOptions, code int, ok bool) {
	opts = setupFlagOptions{
		avatarMode:    newEnumFlag("avatar mode", setupAvatarModes),
		animationMode: newEnumFlag("animation mode", setupAnimationModes),
	}
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addConfigFlag(fs, &opts.cfgPath)
	fs.BoolVar(&opts.nonInteractive, "non-interactive", false, "write config from flags and current defaults without prompts")
	fs.Var(&opts.username, "username", "Twitch login name to write to config")
	fs.Var(&opts.clientID, "client-id", "Twitch app client ID to write to config")
	fs.Var(&opts.channels, "channel", "default Twitch channel; repeat for multiple channels")
	fs.Var(&opts.channels, "channels", "comma-separated default Twitch channels (adds to --channel)")
	fs.Var(&opts.enableMouse, "enable-mouse", "enable terminal mouse support")
	fs.Var(&opts.avatarMode, "avatar-mode", "avatar mode: off or initials")
	fs.Var(&opts.animationMode, "animation-mode", "animation mode: off, reduced, or fast")
	fs.BoolVar(&opts.login, "login", false, "run twi login after writing non-secret config")
	fs.BoolVar(&opts.loginDryRun, "login-dry-run", false, "run twi login --dry-run after writing non-secret config")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), setupUsage)
		fs.PrintDefaults()
	}

	var parseOutput bytes.Buffer
	fs.SetOutput(&parseOutput)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return opts, 0, false
		}
		_, _ = io.Copy(stderr, &parseOutput)
		return opts, 2, false
	}
	fs.SetOutput(stderr)
	if rejectPositionalArgs(fs, "setup", stderr) {
		return opts, 2, false
	}
	if opts.login && opts.loginDryRun {
		fmt.Fprintln(stderr, "choose only one of --login or --login-dry-run")
		return opts, 2, false
	}
	return opts, 0, true
}

// setupCredentialAction is what setup should do about credentials once the
// non-secret config is written: nothing, hand off to `twi login`, or hand off
// to a login dry run. The flags choose it, and the wizard may change it.
func setupCredentialActionFor(opts setupFlagOptions) setupCredentialAction {
	switch {
	case opts.loginDryRun:
		return setupCredentialDryRun
	case opts.login:
		return setupCredentialLogin
	default:
		return setupCredentialSkip
	}
}

func (r *runner) runSetupContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, code, ok := parseSetupFlags(args, stdout, stderr)
	if !ok {
		return code
	}

	cfg, err := config.Load(os.Environ(), config.Overrides{ConfigPath: opts.cfgPath})
	if err != nil {
		reportLoadConfigError(stderr, err)
		return 1
	}
	applySetupFlagOptions(&cfg, opts)

	action := setupCredentialActionFor(opts)
	if !opts.nonInteractive {
		wizard := setupWizard{
			reader: bufio.NewReader(contextReader{ctx, stdin}),
			stdout: stdout,
		}
		action, err = wizard.Run(&cfg, action)
		if err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(stderr, "setup canceled before all prompts were answered; rerun with --non-interactive for CI")
				return 2
			}
			fmt.Fprintf(stderr, "setup input: %v\n", err)
			return 1
		}
	}
	if err := validateAndNormalizeSetupConfig(&cfg); err != nil {
		fmt.Fprintf(stderr, "setup config: %s\n", config.RedactDisplayValue(err.Error()))
		return 2
	}

	// Setup deliberately materializes the env-merged effective config: its job
	// is to capture the configuration the flags or wizard just confirmed, so
	// values that arrived via the environment are written along with the rest.
	if ctx.Err() != nil {
		return 1
	}
	if err := config.WriteNonSecretFile(cfg.Path, cfg); err != nil {
		fmt.Fprintf(stderr, "write config: %s\n", config.RedactDisplayValue(err.Error()))
		return 1
	}
	displayPath := config.RedactDisplayValue(cfg.Path)
	fmt.Fprintf(stdout, "Updated non-secret config: %s\n", displayPath)
	fmt.Fprintln(stdout, "Credential values stay outside config setup. On supported Unix platforms, use `twi login` to save tokens privately.")

	switch action {
	case setupCredentialLogin:
		fmt.Fprintln(stdout, "Starting login handoff.")
		return r.runLoginContext(ctx, []string{"--config", cfg.Path}, stdout, stderr)
	case setupCredentialDryRun:
		fmt.Fprintln(stdout, "Starting login dry run.")
		return r.runLoginContext(ctx, []string{"--config", cfg.Path, "--dry-run"}, stdout, stderr)
	default:
		fmt.Fprintf(stdout, "Next: run `twi login --config %s` when your Twitch app client ID and client secret are ready.\n", displayPath)
		return 0
	}
}

func applySetupFlagOptions(cfg *config.Config, opts setupFlagOptions) {
	if opts.username.set {
		cfg.Twitch.Username = strings.TrimSpace(opts.username.value)
	}
	if opts.clientID.set {
		cfg.Twitch.ClientID = strings.TrimSpace(opts.clientID.value)
	}
	if len(opts.channels) > 0 {
		cfg.DefaultChannels = slices.Clone([]string(opts.channels))
	}
	if opts.enableMouse.set {
		cfg.Features.EnableMouse = opts.enableMouse.value
	}
	if opts.avatarMode.set {
		cfg.Features.AvatarMode = opts.avatarMode.value
	}
	if opts.animationMode.set {
		cfg.Features.AnimationMode = opts.animationMode.value
	}
}

func validateAndNormalizeSetupConfig(cfg *config.Config) error {
	var err error
	if cfg.DefaultChannels, err = validateSetupChannels(cfg.DefaultChannels); err != nil {
		return err
	}
	if cfg.Features.AvatarMode, err = normalizeSetupEnum("avatar mode", cfg.Features.AvatarMode, setupAvatarModes); err != nil {
		return err
	}
	if cfg.Features.AnimationMode, err = normalizeSetupEnum("animation mode", cfg.Features.AnimationMode, setupAnimationModes); err != nil {
		return err
	}
	return nil
}

func normalizeSetupEnum(name, value string, allowed []string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if slices.Contains(allowed, value) {
		return value, nil
	}
	return "", fmt.Errorf("%s must be one of: %s", name, strings.Join(allowed, ", "))
}

type setupWizard struct {
	reader *bufio.Reader
	stdout io.Writer
}

func (w setupWizard) Run(cfg *config.Config, defaultAction setupCredentialAction) (setupCredentialAction, error) {
	fmt.Fprintln(w.stdout, "twi setup")
	fmt.Fprintf(w.stdout, "Config file: %s\n", config.RedactDisplayValue(cfg.Path))
	fmt.Fprintln(w.stdout, "Setup writes non-secret settings only. It never asks for OAuth tokens or client secrets.")

	username, err := w.promptText("Twitch username", cfg.Twitch.Username)
	if err != nil {
		return "", err
	}
	cfg.Twitch.Username = username

	clientID, err := w.promptText("Twitch app client ID", cfg.Twitch.ClientID)
	if err != nil {
		return "", err
	}
	cfg.Twitch.ClientID = clientID

	channels, err := w.promptChannels("Default channels", cfg.DefaultChannels)
	if err != nil {
		return "", err
	}
	cfg.DefaultChannels = channels

	avatarMode, err := w.promptEnum("Avatar mode", cfg.Features.AvatarMode, setupAvatarModes)
	if err != nil {
		return "", err
	}
	cfg.Features.AvatarMode = avatarMode

	animationMode, err := w.promptEnum("Animation mode", cfg.Features.AnimationMode, setupAnimationModes)
	if err != nil {
		return "", err
	}
	cfg.Features.AnimationMode = animationMode

	enableMouse, err := w.promptBool("Enable mouse", cfg.Features.EnableMouse)
	if err != nil {
		return "", err
	}
	cfg.Features.EnableMouse = enableMouse

	action, err := w.promptCredentialAction(defaultAction)
	if err != nil {
		return "", err
	}
	return action, nil
}

func (w setupWizard) promptText(label, current string) (string, error) {
	fmt.Fprintf(w.stdout, "%s [%s]: ", label, current)
	value, err := w.readLine()
	if err != nil {
		return "", err
	}
	if value == "" {
		return strings.TrimSpace(current), nil
	}
	return strings.TrimSpace(value), nil
}

func (w setupWizard) promptChannels(label string, current []string) ([]string, error) {
	defaultValue := strings.Join(current, ",")
	for {
		fmt.Fprintf(w.stdout, "%s [%s]: ", label, defaultValue)
		value, err := w.readLine()
		if err != nil {
			return nil, err
		}
		channels := twitch.NormalizeChannels(strings.Split(cmp.Or(value, defaultValue), ","))
		invalid, found := firstInvalidChannel(channels)
		if !found {
			return channels, nil
		}
		fmt.Fprintf(w.stdout, "Invalid channel %q. Enter Twitch logins separated by commas.\n", config.RedactDisplayValue(invalid))
	}
}

func (w setupWizard) promptBool(label string, current bool) (bool, error) {
	defaultValue := "n"
	if current {
		defaultValue = "y"
	}
	for {
		fmt.Fprintf(w.stdout, "%s (y/n) [%s]: ", label, defaultValue)
		value, err := w.readLine()
		if err != nil {
			return false, err
		}
		if value == "" {
			return current, nil
		}
		switch strings.ToLower(value) {
		case "y", "yes", "true", "1", "on":
			return true, nil
		case "n", "no", "false", "0", "off":
			return false, nil
		default:
			fmt.Fprintln(w.stdout, "Choose y or n.")
		}
	}
}

func (w setupWizard) promptEnum(label, current string, allowed []string) (string, error) {
	current = strings.ToLower(strings.TrimSpace(current))
	currentAllowed := slices.Contains(allowed, current)
	for {
		if currentAllowed {
			fmt.Fprintf(w.stdout, "%s (%s) [%s]: ", label, strings.Join(allowed, "/"), current)
		} else {
			fmt.Fprintf(w.stdout, "%s (%s): ", label, strings.Join(allowed, "/"))
		}
		value, err := w.readLine()
		if err != nil {
			return "", err
		}
		if value == "" {
			if currentAllowed {
				return current, nil
			}
			w.printChooseOneOf(allowed)
			continue
		}
		value = strings.ToLower(strings.TrimSpace(value))
		if slices.Contains(allowed, value) {
			return value, nil
		}
		w.printChooseOneOf(allowed)
	}
}

func (w setupWizard) promptCredentialAction(current setupCredentialAction) (setupCredentialAction, error) {
	if current == "" {
		current = setupCredentialSkip
	}
	allowed := []string{string(setupCredentialSkip), string(setupCredentialLogin), string(setupCredentialDryRun)}
	for {
		fmt.Fprintf(w.stdout, "Credential setup (%s) [%s]: ", strings.Join(allowed, "/"), current)
		value, err := w.readLine()
		if err != nil {
			return "", err
		}
		if value == "" {
			return current, nil
		}
		value = strings.ToLower(strings.TrimSpace(value))
		if slices.Contains(allowed, value) {
			return setupCredentialAction(value), nil
		}
		w.printChooseOneOf(allowed)
	}
}

func (w setupWizard) printChooseOneOf(allowed []string) {
	fmt.Fprintf(w.stdout, "Choose one of: %s.\n", strings.Join(allowed, ", "))
}

func (w setupWizard) readLine() (string, error) {
	line, err := w.reader.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) && line != "" {
			return strings.TrimSpace(line), nil
		}
		return "", err
	}
	return strings.TrimSpace(line), nil
}

type optionalTextFlag struct {
	value string
	set   bool
}

func (f *optionalTextFlag) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("value cannot be empty")
	}
	f.value = value
	f.set = true
	return nil
}

func (f *optionalTextFlag) String() string {
	return f.value
}

type optionalBoolFlag struct {
	value bool
	set   bool
}

func (f *optionalBoolFlag) Set(value string) error {
	parsed, err := strconv.ParseBool(strings.TrimSpace(value))
	if err != nil {
		return err
	}
	f.value = parsed
	f.set = true
	return nil
}

func (f *optionalBoolFlag) String() string {
	if !f.set {
		return ""
	}
	return strconv.FormatBool(f.value)
}

func (f *optionalBoolFlag) IsBoolFlag() bool {
	return true
}

type enumFlag struct {
	name    string
	allowed []string
	value   string
	set     bool
}

func newEnumFlag(name string, allowed []string) enumFlag {
	return enumFlag{name: name, allowed: allowed}
}

func (f *enumFlag) Set(value string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if !slices.Contains(f.allowed, value) {
		return fmt.Errorf("%s must be one of: %s", f.name, strings.Join(f.allowed, ", "))
	}
	f.value = value
	f.set = true
	return nil
}

func (f *enumFlag) String() string {
	return f.value
}
