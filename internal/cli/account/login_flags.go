package account

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli/parse"
)

const loginUsage = `Usage:
  twi login [--config path] [--account NAME] [--capability NAME] [--device]
            [--redirect-uri url] [--timeout duration] [--dry-run] [--write-default-config]

Starts Twitch OAuth login. The default capability, tui, requests:
  chat:read                    read Twitch IRC chat
  chat:edit                    send Twitch IRC chat
  channel:manage:broadcast     view/edit your stream's title, category,
                                language, and tags (Stream Info tab), and
                                create/list stream markers (Misc tab)
  moderator:read:followers     show your follower count in the status line
  channel:read:subscriptions   show your subscriber count in the status line
  clips:edit                   create clips of your active stream (/clip)
  user:read:follows            build the /channels picker from channels you follow

Any other --capability requests only the scopes of that one job (see
docs/auth.md); --dry-run prints the scopes a login would request.

Required for authorization-code login:
  TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID
  TWI_TWITCH_CLIENT_SECRET or TWITCH_CLIENT_SECRET

Behavior:
  twi opens a browser, listens for the localhost OAuth callback, validates the
  returned token with Twitch, and prints only identity/scope status. Access
  tokens, refresh tokens, callback codes, OAuth state, authorization URLs, and
  client secrets are not printed. Successful logins save tokens through the
  private credential store on supported Unix platforms. Non-Unix builds keep
  saved credentials disabled, so use environment variables or a private flat
  config file there. Environment variables and flat config credentials still
  take precedence when present.

  --device uses Twitch's device grant flow and displays the activation URL and
  user code for consent in another browser. It does not open a local browser or
  listen for a callback. The private device code and tokens are never printed.
  Device login requires a client ID; confidential clients use their configured
  client secret. An explicitly selected --account never falls back to another
  account's environment credentials.

  The redirect URI defaults to --redirect-uri's flag default unless
  twitch_redirect_url (or TWI_TWITCH_REDIRECT_URL / TWITCH_REDIRECT_URL) is
  set in config, in which case that value is used instead; an explicit
  --redirect-uri flag always wins over both. --write-default-config writes a
  starter config.toml (with no secrets) at the effective config path first,
  but only if that file does not already exist, and never during --dry-run.

Flags:
`

// Options is the parsed command line of `twi login`.
type Options struct {
	device      bool
	Account     string
	Capability  string
	configPath  string
	redirectURI string
	// redirectURIExplicit records whether --redirect-uri was actually
	// given, which is how Hooks.Login knows it may fall back to the value in
	// the config file instead.
	redirectURIExplicit bool
	Timeout             time.Duration
	dryRun              bool
	writeDefaultConfig  bool
	debugFlags          parse.DebugFlags
}

// ParseLoginFlags parses the `twi login` command line. A non-nil error has
// already been reported: parse.ErrHelp after help, any other after a usage error.
func ParseLoginFlags(args []string, stdout, stderr io.Writer) (opts Options, err error) {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	parse.AddConfig(fs, &opts.configPath)
	fs.BoolVar(&opts.device, "device", false, "authorize on another browser using Twitch's device code flow; no localhost callback")
	fs.StringVar(&opts.Capability, "capability", "tui", "authorization capability `name`: "+strings.Join(auth.Capabilities(), ", "))
	fs.StringVar(&opts.redirectURI, "redirect-uri", DefaultRedirectURI, "localhost OAuth callback `url` registered for the Twitch app")
	fs.StringVar(&opts.Account, "account", "", "save credentials to the account `name` instead of the default one")
	fs.DurationVar(&opts.Timeout, "timeout", defaultLoginTimeout, "maximum time to wait for browser authorization and callback")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "explain login requirements without opening a browser, listening for a callback, or contacting Twitch")
	fs.BoolVar(&opts.writeDefaultConfig, "write-default-config", false, "write a starter config.toml at the effective config path first, only if it does not already exist (skipped during --dry-run)")
	parse.AddDebug(fs, &opts.debugFlags)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), loginUsage)
		fs.PrintDefaults()
	}
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return opts, err
	}
	if parse.RejectArgs(fs, "login", stderr) {
		return opts, parse.ErrUsage
	}
	if _, valid := auth.CapabilityScopes(opts.Capability); !valid {
		fmt.Fprintln(stderr, "unknown login capability")
		return opts, parse.ErrUsage
	}
	if opts.Timeout <= 0 {
		fmt.Fprintln(stderr, "login timeout must be greater than zero")
		return opts, parse.ErrUsage
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "redirect-uri" {
			opts.redirectURIExplicit = true
		}
	})
	if opts.device && opts.redirectURIExplicit {
		fmt.Fprintln(stderr, "--device cannot be combined with --redirect-uri")
		return opts, parse.ErrUsage
	}
	return opts, nil
}
