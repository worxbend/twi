package cli

import (
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// LegacyDependencies is the production wiring while its constructors still
// live in cli. T-132 moves them to internal/bootstrap one family at a time
// and then deletes this forwarder.
func LegacyDependencies() Dependencies {
	return Dependencies{
		NewReader:        newDataReader,
		OpenDelivery:     newProducerDelivery,
		NewChatTransport: liveIRCTransportFactory,
		NewTokenValidator: func() auth.TokenValidator {
			return helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{
				HTTPClient: &http.Client{Timeout: 2 * time.Second},
			})
		},
		Notifier:                  desktopSystemNotifier{},
		OpenHistoryReader:         openSQLiteHistoryReader,
		OpenHistoryWriter:         openSQLiteHistoryWriter,
		OpenExistingHistoryWriter: openExistingSQLiteHistoryWriter,
	}
}
