package account

import (
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/cli/parse"

	"github.com/worxbend/twi/internal/config"
)

// validateSetupChannels applies the wizard's channel rule to channels that
// reach setup without a prompt (config file or environment), so
// --non-interactive cannot save a name the wizard would refuse.
func ValidateChannels(values []string) ([]string, error) {
	channels, err := parse.ParseChannels(values)
	var invalid parse.InvalidChannelError
	if errors.As(err, &invalid) {
		return nil, fmt.Errorf("default channel %q is not a valid Twitch login", config.RedactDisplayValue(invalid.Channel()))
	}
	return channels, err
}
