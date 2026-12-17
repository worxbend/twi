package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// makeDataReader opens the headless reader req selects, with the saved
// credentials of req.Account. req.Secrets learns those credentials before
// any error can quote them.
func (r *runner) makeDataReader(ctx context.Context, req ReaderRequest) (*chatservice.Service, error) {
	if req.Transport == automation.TransportEventSub && len(req.Channels) > twitch.MaxEventSubReadChannels {
		return nil, errTooManyEventSubChannels
	}
	if err := parse.ValidateAccount(req.Account); err != nil {
		return nil, err
	}
	cfg, err := config.Load(r.environ, config.Overrides{ConfigPath: req.ConfigPath})
	if err != nil {
		return nil, dataLocalError{err}
	}
	credentialStatus, err := r.applyAccountCredentials(ctx, &cfg, req.Account)
	if req.Secrets != nil {
		req.Secrets.AddSecrets(cfg.Twitch.OAuthToken, cfg.Twitch.RefreshToken, cfg.Twitch.ClientSecret)
	}
	if err != nil {
		return nil, dataLocalError{err}
	}
	if cfg.Twitch.OAuthToken == "" {
		return nil, fmt.Errorf("auth_scope_missing: missing credentials; run twi login --capability chat-read: %w", twitch.ErrAuthFailed)
	}
	return r.newReader(cfg, credentialStatus, req)
}

// errTooManyEventSubChannels rejects a selection one EventSub session cannot
// read.
var errTooManyEventSubChannels = fmt.Errorf("EventSub supports up to %d selected channels", twitch.MaxEventSubReadChannels)

func isAuthDataError(err error) bool { return errors.Is(err, twitch.ErrAuthFailed) }

type dataLocalError struct{ error }

func (e dataLocalError) Unwrap() error { return e.error }
