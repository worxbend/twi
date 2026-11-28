package doctor

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/theme"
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
	err := storage.CheckReadableFile(path)
	switch {
	case err == nil && len(loadWarnings) > 0:
		return warnCheck(name, strings.Join(loadWarnings, "; "))
	case err == nil:
		return okCheck(name, fmt.Sprintf("%s (readable)", displayPath))
	case errors.Is(err, storage.ErrPathIsDirectory):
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

func credentialCheck(name, value, missingDetail string) Check {
	if strings.TrimSpace(value) == "" {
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
		return okCheck(name, "none configured; open one with /channels, or set --channel/--channels/TWI_DEFAULT_CHANNELS")
	case 1:
		return okCheck(name, "one configured")
	default:
		return okCheck(name, fmt.Sprintf("%d configured", len(channels)))
	}
}

// clientSecretCheck reports whether unattended token refresh can actually
// run, which is not the same question as whether a secret is configured.
//
// Twitch access tokens expire after roughly four hours. twi refreshes on auth
// failure, but the refresh flow needs the client secret, and `twi login` does
// not save one: the credential store holds the refresh token and client ID
// and nothing else. So the common setup -- log in, start chatting -- has a
// refresh token that can never be redeemed, and chat drops mid-session with
// nothing having warned about it. That deserves a warning here rather than
// the old "optional OAuth client-secret flow unavailable".
func clientSecretCheck(cfg config.TwitchConfig) Check {
	const name = "client secret"
	if strings.TrimSpace(cfg.ClientSecret) != "" {
		return okCheck(name, "set; unattended token refresh can run")
	}
	if strings.TrimSpace(cfg.RefreshToken) == "" {
		return warnCheck(name, "not set; optional OAuth client-secret flow unavailable")
	}
	return warnCheck(name, "not set, so the saved refresh token cannot be redeemed: "+
		"live chat will disconnect when the access token expires (about 4 hours) and will not recover on its own. "+
		"Set TWI_TWITCH_CLIENT_SECRET to the secret from your Twitch application, or re-run `twi login` when chat drops")
}

func featureModesCheck(features config.FeatureConfig) Check {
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
	if unknown := unknownFeatureModes(features); len(unknown) > 0 {
		return warnCheck("feature modes", detail+"; unknown: "+strings.Join(unknown, ", "))
	}
	return okCheck("feature modes", detail)
}

// unknownFeatureModes names any feature setting whose value is not one the
// program understands.
//
// Every legal set comes from the package that owns the setting, so a mode
// added there cannot be missed here -- which used to make doctor report a
// valid config as "unknown". The labels stay short and hand-written, because
// they are what the user reads.
func unknownFeatureModes(features config.FeatureConfig) []string {
	var unknown []string
	if !oneOf(features.AvatarMode, config.AvatarModes()...) {
		unknown = append(unknown, "avatar="+features.AvatarMode)
	}
	if !oneOf(features.AnimationMode, animation.Modes()...) {
		unknown = append(unknown, "animation="+features.AnimationMode)
	}
	if strings.TrimSpace(features.ThemeName) != "" && !oneOf(features.ThemeName, append(theme.PresetNames(), "custom")...) {
		unknown = append(unknown, "theme="+features.ThemeName)
	}
	if !oneOf(features.StreamStatusMode, config.StreamStatusModes()...) {
		unknown = append(unknown, "stream_status="+features.StreamStatusMode)
	}
	if !oneOf(features.EmoteAutocompleteMode, config.EmoteAutocompleteModes()...) {
		unknown = append(unknown, "emote_autocomplete="+features.EmoteAutocompleteMode)
	}
	if !oneOf(features.MessageLayout, render.LayoutModes()...) {
		unknown = append(unknown, "message_layout="+features.MessageLayout)
	}
	if !oneOf(features.BadgeMode, render.BadgeModes()...) {
		unknown = append(unknown, "badge_mode="+features.BadgeMode)
	}
	return unknown
}

// streamStatusCheck reports whether the real-broadcast LIVE indicator can
// poll Twitch Helix "Get Streams" (see cli.newStreamStatusResolver): it
// needs stream_status_mode enabled plus a Client ID and OAuth token.
func streamStatusCheck(cfg config.Config) Check {
	const name = "stream status polling"
	if strings.EqualFold(strings.TrimSpace(cfg.Features.StreamStatusMode), "off") {
		return warnCheck(name, "disabled by stream_status_mode=off; the LIVE indicator will show OFFLINE")
	}
	var missing []string
	if strings.TrimSpace(cfg.Twitch.ClientID) == "" {
		missing = append(missing, "twitch_client_id")
	}
	if strings.TrimSpace(cfg.Twitch.OAuthToken) == "" {
		missing = append(missing, "twitch_oauth_token")
	}
	if len(missing) > 0 {
		return warnCheck(name, "unavailable until "+strings.Join(missing, " and ")+" is set; the LIVE indicator will show OFFLINE")
	}
	return okCheck(name, "Twitch Helix Get Streams is configured; LIVE reflects real broadcast status")
}

func oneOf(value string, allowed ...string) bool {
	return slices.Contains(allowed, value)
}
