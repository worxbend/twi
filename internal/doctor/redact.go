package doctor

import (
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
)

// redactedMarker is what twi's diagnostic output prints in place of a
// credential. internal/auth uses "<redacted>" for the same purpose; this
// package keeps the bracket form because it is what `twi doctor` and
// `twi config show` have always printed.
const redactedMarker = "[redacted]"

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
