// Package doctor implements `twi doctor`: a read-only check of whether this
// machine is set up to run twi, and an explanation of anything that is not.
//
// It lives outside internal/app because it is not part of the terminal UI. It
// draws nothing, holds no shell state, and imports neither Bubble Tea nor
// lipgloss -- it reads configuration, credentials, the terminal environment
// and the filesystem, never writing to any of them, and returns a Report
// that the CLI prints. Keeping it in the UI package meant those 600 lines were
// rebuilt and reasoned about alongside chat rendering, and it was the only
// reason internal/app depended on internal/storage at all.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
)

// redactedMarker is what twi's diagnostic output prints in place of a
// credential. internal/auth uses "<redacted>" for the same purpose; this
// package keeps the bracket form because it is what `twi doctor` and
// `twi config show` have always printed.
const redactedMarker = "[redacted]"

type Status string

type Report struct {
	Checks []Check
}

type Check struct {
	Name   string
	Status Status
	Detail string
}

type Options struct {
	Environ           []string
	CacheDir          string
	ConfigLoadError   error
	ReachabilityProbe ReachabilityProbe
	TokenValidator    twitch.TokenValidator
}

type ReachabilityProbe func(context.Context) error

func Run(ctx context.Context, cfg config.Config) Report {
	return RunWithOptions(ctx, cfg, Options{
		Environ:           os.Environ(),
		ReachabilityProbe: ProbeTwitchIRCReachability,
	})
}

func RunWithOptions(ctx context.Context, cfg config.Config, opts Options) Report {
	if opts.Environ == nil {
		opts.Environ = os.Environ()
	}
	if opts.ReachabilityProbe == nil {
		opts.ReachabilityProbe = ProbeTwitchIRCReachability
	}

	env := envMap(opts.Environ)
	checks := []Check{
		configPathCheck(cfg.Path, cfg.Warnings, opts.ConfigLoadError),
		usernameCheck(cfg.Twitch.Username),
		credentialCheck("oauth token", cfg.Twitch.OAuthToken, "live chat unavailable until TWI_TWITCH_OAUTH_TOKEN or TWITCH_ACCESS_TOKEN is set"),
		credentialCheck("refresh token", cfg.Twitch.RefreshToken, "auth refresh unavailable until TWI_TWITCH_REFRESH_TOKEN or TWITCH_REFRESH_TOKEN is set"),
		credentialCheck("client id", cfg.Twitch.ClientID, "optional Helix/API features unavailable"),
		clientSecretCheck(cfg.Twitch),
		channelsCheck(cfg.DefaultChannels),
		tokenValidationCheck(ctx, cfg, opts.TokenValidator),
		reachabilityCheck(ctx, opts.ReachabilityProbe),
		terminalCheck(env),
		colorCheck(env),
		mouseCheck(env),
		cacheCheck(opts.CacheDir),
		legacyAssetCacheCheck(opts.CacheDir),
		featureModesCheck(cfg.Features),
		streamStatusCheck(cfg),
	}

	redactor := sensitiveRedactor(cfg)
	for i := range checks {
		checks[i].Detail = redactor.RedactDisplay(checks[i].Detail)
	}
	return Report{Checks: checks}
}

func tokenValidationCheck(ctx context.Context, cfg config.Config, validator twitch.TokenValidator) Check {
	// Every result of this check is reported under the same name, and every
	// one but the last is a warning, so both are bound once here.
	warn := func(parts ...string) Check {
		return warnCheck("token validation", joinTokenValidationDetails(parts...))
	}

	if strings.TrimSpace(cfg.Twitch.OAuthToken) == "" {
		return warn("skipped; OAuth token missing")
	}
	if validator == nil {
		return warn("not available; required scopes " + tokenScopesCSV(twitch.RequiredIRCScopes()) + " were not verified")
	}

	validation, err := validator.ValidateToken(ctx, tokenCredentialsFromConfig(cfg.Twitch))
	if err != nil {
		outcome := "failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			outcome = "canceled"
		}
		return warn(fmt.Sprintf("%s: %v; token identity, expiry, and scopes were not verified", outcome, err))
	}

	// capabilities is what the token may do and for how long. summary
	// prefixes that with who it belongs to, and detailed puts a leading
	// explanation in front of the whole thing -- between them they build
	// every result below, which previously repeated these four lines five
	// times over.
	capabilities := func() []string {
		return []string{
			tokenScopeDetail("granted scopes", validation.Scopes),
			tokenExpiryDetail(validation.ExpiresAt),
			refreshAvailabilityDetail(validation.RefreshAvailable, cfg.Twitch),
		}
	}
	summary := func() []string {
		return append([]string{tokenIdentityDetail(validation.Identity)}, capabilities()...)
	}
	detailed := func(lead string) []string {
		return append([]string{lead}, summary()...)
	}
	missing := validation.MissingRequiredIRCScopes()

	if validation.Status == twitch.TokenValidationValid && twitch.LoginMismatch(cfg.Twitch.Username, validation.Identity.Login) {
		return warn(staleUsernameDetail(cfg.Twitch.Username, validation.Identity.Login))
	}

	switch validation.Status {
	case twitch.TokenValidationValid:
	case twitch.TokenValidationMalformed:
		return warn(
			tokenValidationDetail(validation, "malformed OAuth token"),
			refreshAvailabilityDetail(validation.RefreshAvailable, cfg.Twitch),
		)
	case twitch.TokenValidationExpired:
		return warn(
			tokenValidationDetail(validation, "OAuth token expired"),
			tokenExpiryDetail(validation.ExpiresAt),
			refreshAvailabilityDetail(validation.RefreshAvailable, cfg.Twitch),
		)
	case twitch.TokenValidationWrongUser:
		// Not a blocker: live chat authenticates as the token's own account
		// and ignores a stale twitch_username, so this only flags config that
		// no longer matches reality.
		return warn(detailed(staleUsernameDetail(cfg.Twitch.Username, validation.Identity.Login))...)
	case twitch.TokenValidationMissingScope:
		lead := tokenValidationDetail(validation, "missing required IRC scope")
		if len(missing) > 0 {
			lead = "missing required scopes: " + tokenScopesCSV(missing)
		}
		return warn(detailed(lead)...)
	default:
		return warn(tokenValidationDetail(validation, "token validation returned unknown state"))
	}

	// The token is valid; the only thing that can still make this a warning
	// is a required scope that was never granted.
	if len(missing) > 0 {
		return warn(detailed("missing required scopes: " + tokenScopesCSV(missing))...)
	}
	return okCheck("token validation", joinTokenValidationDetails(append(
		[]string{
			tokenIdentityDetail(validation.Identity),
			"required scopes present: " + tokenScopesCSV(twitch.RequiredIRCScopes()),
		},
		capabilities()...)...))
}

// staleUsernameDetail explains a configured username that disagrees with the
// token owner, and what twi will do about it.
func staleUsernameDetail(configured, actual string) string {
	configured = strings.TrimSpace(configured)
	actual = strings.TrimSpace(actual)
	if actual == "" {
		return "OAuth token identity is unknown"
	}
	if configured == "" || strings.EqualFold(configured, actual) {
		return "OAuth token belongs to " + actual
	}
	return fmt.Sprintf(
		"configured twitch_username %q is stale; the token belongs to %q and live chat will connect as %q (channels are unaffected)",
		configured, actual, actual,
	)
}

func tokenCredentialsFromConfig(cfg config.TwitchConfig) twitch.TokenCredentials {
	return twitch.TokenCredentials{
		Username:     cfg.Username,
		OAuthToken:   cfg.OAuthToken,
		RefreshToken: cfg.RefreshToken,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
	}
}

func tokenValidationDetail(validation twitch.TokenValidationResult, fallback string) string {
	if detail := strings.TrimSpace(validation.Detail); detail != "" {
		return detail
	}
	return fallback
}

// refreshAvailabilityDetail names which credential is missing rather than
// reporting a bare "unavailable", because the three inputs come from three
// different places (login, config, the Twitch developer console) and knowing
// which one is absent is the whole difference between an actionable warning
// and a shrug. The validator is the authority on whether refresh works, since
// it saw the credentials actually used.
func refreshAvailabilityDetail(available bool, cfg config.TwitchConfig) string {
	if available {
		return "refresh credentials are available"
	}
	var missing []string
	if strings.TrimSpace(cfg.RefreshToken) == "" {
		missing = append(missing, "refresh token")
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		missing = append(missing, "client id")
	}
	if strings.TrimSpace(cfg.ClientSecret) == "" {
		missing = append(missing, "client secret")
	}
	if len(missing) == 0 {
		return "refresh credentials are unavailable"
	}
	return "refresh credentials are unavailable (missing " + strings.Join(missing, ", ") + ")"
}

func tokenIdentityDetail(identity twitch.TokenIdentity) string {
	login := strings.TrimSpace(identity.Login)
	userID := strings.TrimSpace(identity.UserID)
	displayName := strings.TrimSpace(identity.DisplayName)
	switch {
	case login == "" && userID == "" && displayName == "":
		return "identity unavailable"
	case login != "" && userID != "":
		return fmt.Sprintf("identity %s (id %s)", login, userID)
	case login != "":
		return "identity " + login
	case displayName != "":
		return "identity " + displayName
	default:
		return "identity id " + userID
	}
}

func tokenScopeDetail(label string, scopes []twitch.TokenScope) string {
	if len(scopes) == 0 {
		return label + " unavailable"
	}
	return label + ": " + tokenScopesCSV(scopes)
}

func tokenExpiryDetail(expiresAt time.Time) string {
	if expiresAt.IsZero() {
		return "expiry unavailable"
	}
	return "expires at " + expiresAt.UTC().Format(time.RFC3339)
}

func joinTokenValidationDetails(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "; ")
}

func tokenScopesCSV(scopes []twitch.TokenScope) string {
	values := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		values = append(values, string(scope))
	}
	return strings.Join(values, ", ")
}

// sensitiveRedactor builds the redactor that makes diagnostic lines safe to
// print.
//
// The rules live in internal/auth, which owns this policy for the whole
// program; this package used to carry its own copy of the patterns. The
// placeholder stays "[redacted]" because that is what the rest of twi's
// diagnostic output already prints, and keeping a surface's own marker is
// exactly the reason WithPlaceholder exists -- previously it was the reason
// this package kept its own patterns, which is how they drifted.
func sensitiveRedactor(cfg config.Config) auth.Redactor {
	values := make([]auth.Secret, 0, 4)
	for _, secret := range sensitiveValues(cfg) {
		values = append(values, auth.NewSecret(secret))
	}
	return auth.NewRedactor(values...).WithPlaceholder(redactedMarker)
}

func sensitiveValues(cfg config.Config) []string {
	values := []string{cfg.Twitch.OAuthToken, cfg.Twitch.RefreshToken, cfg.Twitch.ClientSecret}
	token := strings.TrimSpace(cfg.Twitch.OAuthToken)
	if prefix, body, ok := strings.Cut(token, ":"); ok && strings.EqualFold(prefix, "oauth") {
		values = append(values, body)
	}
	return values
}

func okCheck(name, detail string) Check {
	return Check{Name: name, Status: StatusOK, Detail: detail}
}

func warnCheck(name, detail string) Check {
	return Check{Name: name, Status: StatusWarn, Detail: detail}
}
