package cli

import (
	"fmt"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// validateSetupChannels applies the wizard's channel rule to channels that
// reach setup without a prompt (config file or environment), so
// --non-interactive cannot save a name the wizard would refuse.
func validateSetupChannels(values []string) ([]string, error) {
	channels := twitch.NormalizeChannels(values)
	if invalid, found := firstInvalidChannel(channels); found {
		return nil, fmt.Errorf("default channel %q is not a valid Twitch login", config.RedactDisplayValue(invalid))
	}
	return channels, nil
}

// firstInvalidChannel returns the first channel twitch.ParseChannel rejects.
func firstInvalidChannel(channels []string) (string, bool) {
	for _, channel := range channels {
		if _, err := twitch.ParseChannel(channel); err != nil {
			return channel, true
		}
	}
	return "", false
}
