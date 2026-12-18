package doctor

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/worxbend/twi/internal/config"
)

// configPathCheck reports whether the config file loaded. A file that loaded
// with warnings, such as credentials in a file other users can read, is a
// warning carrying those messages; config.Load already redacts their paths.
func configPathCheck(path string, loadWarnings []string, loadErr error) Check {
	const name = "config file"
	if strings.TrimSpace(path) == "" {
		return warnCheck(name, "path unavailable")
	}
	displayPath := config.RedactDisplayValue(path)
	if loadErr != nil {
		return warnCheck(name, fmt.Sprintf("%s (load failed: %s; using env/defaults)", displayPath, config.RedactDisplayValue(loadErr.Error())))
	}
	err := checkReadableFile(path)
	switch {
	case err == nil && len(loadWarnings) > 0:
		return warnCheck(name, strings.Join(loadWarnings, "; "))
	case err == nil:
		return okCheck(name, fmt.Sprintf("%s (readable)", displayPath))
	case errors.Is(err, errPathIsDirectory):
		return warnCheck(name, fmt.Sprintf("%s is a directory", displayPath))
	case errors.Is(err, os.ErrNotExist):
		return warnCheck(name, fmt.Sprintf("%s (not found; using env/defaults)", displayPath))
	default:
		return warnCheck(name, fmt.Sprintf("%s (%s)", displayPath, config.RedactDisplayValue(err.Error())))
	}
}

// usernameCheck reports the configured login as optional context rather than
// a requirement.
//
// twi derives the IRC login from the OAuth token itself, so a missing
// twitch_username costs nothing; the config value is only a fallback for when
// Twitch's validation endpoint is unreachable. Doctor used to say live chat
// was "unavailable until TWI_TWITCH_USERNAME is set", which sent people to
// configure something that has not been required since the login became
// token-derived.
func usernameCheck(username string) Check {
	if strings.TrimSpace(username) == "" {
		return okCheck("twitch username", "not set; the login is derived from the OAuth token")
	}
	return okCheck("twitch username", "set; used only as a fallback if token validation is unreachable")
}

func credentialCheck(name string, present bool, missingDetail string) Check {
	if !present {
		return warnCheck(name, "missing; "+missingDetail)
	}
	return okCheck(name, "present")
}

func channelsCheck(channels []string) Check {
	const name = "channels"
	switch len(channels) {
	case 0:
		// Not an error: twi starts on the empty state and /channels opens the
		// first one. Still worth naming the persistent options.
		return okCheck(name, "none configured; open one with /channels, or set --channel/--channels/"+envVars("default_channels"))
	case 1:
		return okCheck(name, "one configured")
	default:
		return okCheck(name, fmt.Sprintf("%d configured", len(channels)))
	}
}

// clientSecretCheck reports what unattended token refresh will send, which is
// not the same question as whether a secret is configured.
//
// Twitch access tokens expire after roughly four hours, and `twi login` does
// not save a secret: the credential store holds the refresh token and client
// ID. Twitch lets a public client refresh with just those, so a saved refresh
// token without a secret is fine. Only Twitch knows the application's client
// type, so the line names what a confidential application also needs.
func clientSecretCheck(cfg config.TwitchConfig) Check {
	const name = "client secret"
	if cfg.ClientSecret.Present() {
		return okCheck(name, "set; unattended token refresh can run")
	}
	if !cfg.RefreshToken.Present() {
		return warnCheck(name, "not set; optional OAuth client-secret flow unavailable")
	}
	// Only the TWI_ name: the advice is for configuring an application,
	// not a pointer at the legacy alias.
	return okCheck(name, "not set; token refresh runs as a public client "+
		"(a confidential Twitch application also needs "+config.EnvNamesFor("twitch_client_secret")[0]+")")
}

// envVars names the environment variables config reads for key, the TWI_
// name first ("TWI_X or TWITCH_X"). Advice built from config cannot name a
// variable twi does not read; TestDoctorNamesExistInConfig checks the keys.
func envVars(key string) string {
	return strings.Join(config.EnvNamesFor(key), " or ")
}

func featureModesCheck(cfg config.Config, themeNames []string) Check {
	features := cfg.UI
	detail := fmt.Sprintf(
		"avatar=%s animation=%s theme=%s stream_status=%s emote_autocomplete=%s mouse=%t layout=%s badges=%s highlight_emotes=%t full_username=%t",
		features.AvatarMode,
		features.AnimationMode,
		features.ThemeName,
		features.StreamStatusMode,
		features.EmoteAutocompleteMode,
		features.EnableMouse,
		features.MessageLayout,
		features.BadgeMode,
		features.HighlightEmotes,
		features.FullUsername,
	)
	if unknown := unknownFeatureModes(cfg, themeNames); len(unknown) > 0 {
		return warnCheck("feature modes", detail+"; unknown: "+strings.Join(unknown, ", "))
	}
	return okCheck("feature modes", detail)
}

// unknownFeatureModes names any feature setting whose value is not one the
// program understands.
//
// config.Validate owns every legal set, so a mode added there cannot be missed
// here -- which used to make doctor report a valid config as "unknown". The
// labels stay short and hand-written, because they are what the user reads.
func unknownFeatureModes(cfg config.Config, themeNames []string) []string {
	var unknown []string
	for _, problem := range cfg.Validate(themeNames) {
		unknown = append(unknown, featureModeLabel(problem.Key)+"="+problem.Value)
	}
	return unknown
}

// featureModeLabels shortens the setting keys whose doctor label predates
// the key; any other key is printed as is.
var featureModeLabels = map[string]string{
	"avatar_mode":             "avatar",
	"animation_mode":          "animation",
	"theme_name":              "theme",
	"stream_status_mode":      "stream_status",
	"emote_autocomplete_mode": "emote_autocomplete",
}

func featureModeLabel(key string) string {
	if label, ok := featureModeLabels[key]; ok {
		return label
	}
	return key
}

// streamStatusCheck reports whether the real-broadcast LIVE indicator can
// poll Twitch Helix "Get Streams" (see bootstrap.newStreamStatusResolver): it
// needs stream_status_mode enabled plus a Client ID and OAuth token. Without
// a poll result the status bar shows neither LIVE nor OFFLINE.
func streamStatusCheck(cfg config.Config) Check {
	const name = "stream status polling"
	if cfg.UI.StreamStatusMode.Off() {
		return warnCheck(name, "disabled by stream_status_mode=off; the status bar shows no LIVE/OFFLINE badge")
	}
	var missing []string
	if strings.TrimSpace(cfg.Twitch.ClientID) == "" {
		missing = append(missing, "twitch_client_id")
	}
	if !cfg.Twitch.OAuthToken.Present() {
		missing = append(missing, "twitch_oauth_token")
	}
	if len(missing) > 0 {
		return warnCheck(name, "unavailable until "+strings.Join(missing, " and ")+" is set; the status bar shows no LIVE/OFFLINE badge")
	}
	return okCheck(name, "Twitch Helix Get Streams is configured; LIVE reflects real broadcast status")
}
