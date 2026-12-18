package account

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
)

const setupUsage = `Usage:
  twi setup [--config path] [--non-interactive] [--username login] [--client-id id] [--channel name]...
            [--enable-mouse[=bool]] [--avatar-mode mode] [--animation-mode mode]
            [--login | --login-dry-run]

Creates or updates the flat config file. Setup sets the username, client ID,
default channels, mouse mode, avatar mode, and animation mode from its flags
or prompts, then writes every non-secret persisted setting of the effective
config, environment overrides included, as login --write-default-config does.

Setup does not ask for or write OAuth tokens, refresh tokens, callback codes,
OAuth state, authorization URLs, or client secrets. Use the login handoff to
save tokens through the private credential store on supported Unix platforms.

Flags:
`

type setupCredentialAction string

const (
	CredentialSkip   setupCredentialAction = "skip"
	CredentialLogin  setupCredentialAction = "login"
	CredentialDryRun setupCredentialAction = "dry-run"
)

// The modes `twi setup` will accept, taken from the packages that own them so
// the prompt cannot offer a set the rest of the program disagrees with.
var (
	setupAvatarModes    = config.AvatarModes()
	setupAnimationModes = display.MotionModes()
)

// SetupFlagOptions is the parsed command line of `twi setup`.
type SetupFlagOptions struct {
	cfgPath        string
	nonInteractive bool
	username       parse.OptionalText
	clientID       parse.OptionalText
	channels       []string
	enableMouse    parse.OptionalBool
	avatarMode     parse.Enum
	animationMode  parse.Enum
	login          bool
	loginDryRun    bool
}

// ParseSetupFlags parses the `twi setup` command line. A non-nil error has
// already been reported: parse.ErrHelp after help, any other after a usage error.
func ParseSetupFlags(args []string, stdout, stderr io.Writer) (opts SetupFlagOptions, err error) {
	opts = SetupFlagOptions{
		avatarMode:    parse.NewEnum("avatar mode", setupAvatarModes),
		animationMode: parse.NewEnum("animation mode", setupAnimationModes),
	}
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	parse.AddConfig(fs, &opts.cfgPath)
	fs.BoolVar(&opts.nonInteractive, "non-interactive", false, "write config from flags and current defaults without prompts")
	fs.Var(&opts.username, "username", "Twitch `login` to write as twitch_username")
	fs.Var(&opts.clientID, "client-id", "Twitch app client `id` to write as twitch_client_id")
	fs.Var(parse.ChannelList(&opts.channels), "channel", "default Twitch channel `login`; repeat for multiple channels")
	fs.Var(parse.ChannelList(&opts.channels), "channels", "comma-separated default Twitch channel `logins` (adds to --channel)")
	fs.Var(&opts.enableMouse, "enable-mouse", "enable terminal mouse support")
	fs.Var(&opts.avatarMode, "avatar-mode", "avatar `mode`: off or initials")
	fs.Var(&opts.animationMode, "animation-mode", "animation `mode`: off, reduced, or fast")
	fs.BoolVar(&opts.login, "login", false, "run twi login after writing non-secret config")
	fs.BoolVar(&opts.loginDryRun, "login-dry-run", false, "run twi login --dry-run after writing non-secret config")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), setupUsage)
		fs.PrintDefaults()
	}
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return opts, err
	}
	if parse.RejectArgs(fs, "setup", stderr) {
		return opts, parse.ErrUsage
	}
	if opts.login && opts.loginDryRun {
		fmt.Fprintln(stderr, "choose only one of --login or --login-dry-run")
		return opts, parse.ErrUsage
	}
	return opts, nil
}

// setupCredentialAction is what setup should do about credentials once the
// non-secret config is written: nothing, hand off to `twi login`, or hand off
// to a login dry run. The flags choose it, and the wizard may change it.
func setupCredentialActionFor(opts SetupFlagOptions) setupCredentialAction {
	switch {
	case opts.loginDryRun:
		return CredentialDryRun
	case opts.login:
		return CredentialLogin
	default:
		return CredentialSkip
	}
}

func (h Hooks) Setup(ctx context.Context, in Invocation) exitCode {
	stdin, stdout, stderr := in.Stdin, in.Stdout, in.Stderr
	opts, err := ParseSetupFlags(in.Args, stdout, stderr)
	if err != nil {
		return parse.Exit(err)
	}

	cfg, err := config.Load(h.Environ, config.Overrides{ConfigPath: opts.cfgPath})
	if err != nil {
		parse.ReportConfigError(stderr, err)
		return exitInternal
	}
	applySetupFlagOptions(&cfg, opts)

	action := setupCredentialActionFor(opts)
	if !opts.nonInteractive {
		wizard := Wizard{
			reader: bufio.NewReader(contextReader{ctx, stdin}),
			stdout: stdout,
		}
		action, err = wizard.Run(&cfg, action)
		if err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(stderr, "setup canceled before all prompts were answered; rerun with --non-interactive for CI")
				return exitUsage
			}
			fmt.Fprintf(stderr, "setup input: %s\n", parse.RedactErrorText(err.Error()))
			return exitInternal
		}
	}
	if err := validateAndNormalizeSetupConfig(&cfg); err != nil {
		fmt.Fprintf(stderr, "setup config: %s\n", parse.RedactErrorText(err.Error()))
		return exitUsage
	}

	// Setup deliberately materializes the env-merged effective config: its job
	// is to capture the configuration the flags or wizard just confirmed, so
	// values that arrived via the environment are written along with the rest.
	if ctx.Err() != nil {
		return exitInternal
	}
	if err := config.WriteNonSecretFile(cfg.Path, cfg); err != nil {
		fmt.Fprintf(stderr, "write config: %s\n", parse.RedactErrorText(err.Error()))
		return exitInternal
	}
	displayPath := config.RedactDisplayValue(cfg.Path)
	fmt.Fprintf(stdout, "Updated non-secret config: %s\n", displayPath)
	fmt.Fprintln(stdout, "Credential values stay outside config setup. On supported Unix platforms, use `twi login` to save tokens privately.")

	switch action {
	case CredentialLogin:
		fmt.Fprintln(stdout, "Starting login handoff.")
		return h.Login(ctx, Invocation{Args: []string{"--config", cfg.Path}, Stdout: stdout, Stderr: stderr})
	case CredentialDryRun:
		fmt.Fprintln(stdout, "Starting login dry run.")
		return h.Login(ctx, Invocation{Args: []string{"--config", cfg.Path, "--dry-run"}, Stdout: stdout, Stderr: stderr})
	default:
		fmt.Fprintf(stdout, "Next: run `twi login --config %s` when your Twitch app client ID and client secret are ready.\n", displayPath)
		return exitOK
	}
}

func applySetupFlagOptions(cfg *config.Config, opts SetupFlagOptions) {
	if opts.username.IsSet() {
		cfg.Twitch.Username = strings.TrimSpace(opts.username.Value())
	}
	if opts.clientID.IsSet() {
		cfg.Twitch.ClientID = strings.TrimSpace(opts.clientID.Value())
	}
	if len(opts.channels) > 0 {
		cfg.Chat.DefaultChannels = slices.Clone(opts.channels)
	}
	if opts.enableMouse.IsSet() {
		cfg.UI.EnableMouse = opts.enableMouse.Value()
	}
	if opts.avatarMode.IsSet() {
		cfg.UI.AvatarMode = config.AvatarMode(opts.avatarMode.Value())
	}
	if opts.animationMode.IsSet() {
		cfg.UI.AnimationMode = display.MotionMode(opts.animationMode.Value())
	}
}

func validateAndNormalizeSetupConfig(cfg *config.Config) error {
	var err error
	if cfg.Chat.DefaultChannels, err = ValidateChannels(cfg.Chat.DefaultChannels); err != nil {
		return err
	}
	if cfg.UI.AvatarMode, err = normalizeSetupEnum("avatar mode", cfg.UI.AvatarMode, setupAvatarModes); err != nil {
		return err
	}
	if cfg.UI.AnimationMode, err = normalizeSetupEnum("animation mode", cfg.UI.AnimationMode, setupAnimationModes); err != nil {
		return err
	}
	return nil
}

func normalizeSetupEnum[M ~string](name string, value M, allowed []string) (M, error) {
	value = M(strings.ToLower(strings.TrimSpace(string(value))))
	if slices.Contains(allowed, string(value)) {
		return value, nil
	}
	return "", fmt.Errorf("%s must be one of: %s", name, strings.Join(allowed, ", "))
}
