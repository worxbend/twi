package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// tokenCheckName is the name every result of the token check is reported
// under.
const tokenCheckName = "token validation"

func tokenValidationCheck(ctx context.Context, cfg config.Config, validator twitch.TokenValidator) Check {
	if strings.TrimSpace(cfg.Twitch.OAuthToken) == "" {
		return tokenWarn("skipped; OAuth token missing")
	}
	if validator == nil {
		return tokenWarn("not available; required scopes " + tokenScopesCSV(twitch.RequiredIRCScopes()) + " were not verified")
	}

	validation, err := validator.ValidateToken(ctx, tokenCredentialsFromConfig(cfg.Twitch))
	if err != nil {
		outcome := "failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			outcome = "canceled"
		}
		return tokenWarn(fmt.Sprintf("%s: %v; token identity, expiry, and scopes were not verified", outcome, err))
	}
	return tokenReport{v: validation, cfg: cfg.Twitch}.check()
}

// tokenWarn is a token check warning built from detail parts. Every result
// of the check but the last is a warning.
func tokenWarn(parts ...string) Check {
	return warnCheck(tokenCheckName, joinTokenValidationDetails(parts...))
}

// tokenReport turns a validator's answer into the token check's line.
type tokenReport struct {
	v   twitch.TokenValidationResult
	cfg config.TwitchConfig
}

// check maps the validation status to the report line.
func (r tokenReport) check() Check {
	missing := r.v.MissingRequiredIRCScopes()

	if r.v.Status == twitch.TokenValidationValid && twitch.LoginMismatch(r.cfg.Username, r.v.Identity.Login) {
		return tokenWarn(staleUsernameDetail(r.cfg.Username, r.v.Identity.Login))
	}

	switch r.v.Status {
	case twitch.TokenValidationValid:
	case twitch.TokenValidationMalformed:
		return tokenWarn(
			tokenValidationDetail(r.v, "malformed OAuth token"),
			refreshAvailabilityDetail(r.v.RefreshAvailable, r.cfg),
		)
	case twitch.TokenValidationExpired:
		return tokenWarn(
			tokenValidationDetail(r.v, "OAuth token expired"),
			tokenExpiryDetail(r.v.ExpiresAt),
			refreshAvailabilityDetail(r.v.RefreshAvailable, r.cfg),
		)
	case twitch.TokenValidationWrongUser:
		// Not a blocker: live chat authenticates as the token's own account
		// and ignores a stale twitch_username, so this only flags config that
		// no longer matches reality.
		return tokenWarn(r.detailed(staleUsernameDetail(r.cfg.Username, r.v.Identity.Login))...)
	case twitch.TokenValidationMissingScope:
		lead := tokenValidationDetail(r.v, "missing required IRC scope")
		if len(missing) > 0 {
			lead = "missing required scopes: " + tokenScopesCSV(missing)
		}
		return tokenWarn(r.detailed(lead)...)
	default:
		return tokenWarn(tokenValidationDetail(r.v, "token validation returned unknown state"))
	}

	// The token is valid; the only thing that can still make this a warning
	// is a required scope that was never granted.
	if len(missing) > 0 {
		return tokenWarn(r.detailed("missing required scopes: " + tokenScopesCSV(missing))...)
	}
	return okCheck(tokenCheckName, joinTokenValidationDetails(append(
		[]string{
			tokenIdentityDetail(r.v.Identity),
			"required scopes present: " + tokenScopesCSV(twitch.RequiredIRCScopes()),
		},
		r.capabilities()...)...))
}

// capabilities is what the token may do and for how long. summary prefixes
// that with who it belongs to, and detailed puts a leading explanation in
// front of the whole thing -- between them they build every result of
// check, which previously repeated these four lines five times over.
func (r tokenReport) capabilities() []string {
	return []string{
		tokenScopeDetail("granted scopes", r.v.Scopes),
		tokenExpiryDetail(r.v.ExpiresAt),
		refreshAvailabilityDetail(r.v.RefreshAvailable, r.cfg),
	}
}

func (r tokenReport) summary() []string {
	return append([]string{tokenIdentityDetail(r.v.Identity)}, r.capabilities()...)
}

func (r tokenReport) detailed(lead string) []string {
	return append([]string{lead}, r.summary()...)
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
