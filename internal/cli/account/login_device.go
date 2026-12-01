package account

import (
	"context"
	"errors"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
)

// DeviceLogin performs `twi login --device` through
// credentials.DeviceLoginService. It shares the store, save and report steps
// with browser login, so both flows fail with the same exit codes and
// messages and log the same cli.login.* events.
func (h Hooks) DeviceLogin(parent context.Context, cfg config.Config, opts Options, report *Reporter) exitCode {
	request := auth.LoginRequest{ClientID: strings.TrimSpace(cfg.Twitch.ClientID), ClientSecret: cfg.Twitch.ClientSecret, Scopes: loginCapabilityScopes(opts.Capability)}
	if request.ClientID == "" {
		report.failure(parent, "config_invalid", "validate login config", errors.New("device login requires TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID"))
		return exitUsage
	}
	session, ok := h.LoginSession(parent, opts, report)
	if !ok {
		return exitLocalIO
	}
	login := credentials.DeviceLoginService{LoginSession: session, Flow: h.NewDeviceFlow()}
	result, err := login.Run(parent, request)
	return report.finish(parent, result, err)
}
