package cli

import (
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/config"
)

// validateSetupChannels applies the wizard's channel rule to channels that
// reach setup without a prompt (config file or environment), so
// --non-interactive cannot save a name the wizard would refuse.
func validateSetupChannels(values []string) ([]string, error) {
	channels, err := parseChannelList(values)
	var invalid invalidChannelError
	if errors.As(err, &invalid) {
		return nil, fmt.Errorf("default channel %q is not a valid Twitch login", config.RedactDisplayValue(invalid.channel))
	}
	return channels, err
}
