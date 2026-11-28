package doctor

import (
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
)

// redactedMarker is what twi's diagnostic output prints in place of a
// credential. internal/secret uses "<redacted>" for the same purpose; this
// package keeps the bracket form because it is what `twi doctor` and
// `twi config show` have always printed.
const redactedMarker = "[redacted]"

// sensitiveRedactor builds the redactor that makes diagnostic lines safe to
// print.
//
// The rules live in internal/secret, which owns this policy for the whole
// program; this package used to carry its own copy of the patterns. The
// placeholder stays "[redacted]" because that is what the rest of twi's
// diagnostic output already prints, and keeping a surface's own marker is
// exactly the reason WithPlaceholder exists -- previously it was the reason
// this package kept its own patterns, which is how they drifted.
//
// The OAuth token needs no "oauth:" split here: NewRedactor already redacts
// a prefixed token both with and without its prefix.
func sensitiveRedactor(cfg config.Config) secret.Redactor {
	return secret.NewRedactor(
		secret.NewSecret(cfg.Twitch.OAuthToken),
		secret.NewSecret(cfg.Twitch.RefreshToken),
		secret.NewSecret(cfg.Twitch.ClientSecret),
	).WithPlaceholder(redactedMarker)
}
