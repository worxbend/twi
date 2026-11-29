package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Device-flow rejections. Each rule has its own sentinel so a test can tell
// which one fired; the text is what `twi login --device` prints.
var (
	errDeviceChallenge         = errors.New("invalid device authorization challenge")
	errDeviceUserCode          = errors.New("invalid device user code")
	errDeviceVerificationURL   = errors.New("invalid Twitch device verification URL")
	errDeviceVerificationQuery = errors.New("invalid device verification query")
	errDeviceVerificationParam = errors.New("unexpected device verification URL parameter")
	errDeviceCodeMismatch      = errors.New("device verification code mismatch")
	errDevicePublicParam       = errors.New("invalid public device verification parameter")
	errDeviceCodeExposed       = errors.New("private device code appeared in public verification URL")
	errDeviceTokenResponse     = errors.New("invalid device token response")
	errDeviceDenied            = errors.New("device authorization denied by user")
	errDeviceExpired           = errors.New("device authorization expired; restart login")
)

// Bounds on what Twitch may hand back; anything outside them is treated as a
// forged or broken response rather than trusted.
const (
	maxDeviceLifetimeSeconds = 86400
	minDeviceIntervalSeconds = 1
	maxDeviceIntervalSeconds = 60
	minDeviceUserCodeLength  = 4
	maxDeviceUserCodeLength  = 32
)

// The Twitch page a user opens to approve a device login, and the only query
// parameters it may carry.
const (
	deviceVerificationHost   = "www.twitch.tv"
	deviceVerificationPath   = "/activate"
	deviceVerificationPublic = "public"
	deviceVerificationCode   = "device-code"
)

// deviceAuthorizationResponse is the device endpoint's JSON answer.
type deviceAuthorizationResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int64  `json:"expires_in"`
	Interval        int64  `json:"interval"`
}

// devicePollAction is what WaitDevice does after a refused token poll.
type devicePollAction int

const (
	devicePollStop devicePollAction = iota
	devicePollRetry
	devicePollSlowDown
)

// validateDeviceAuthorization checks the challenge fields and the user code.
func validateDeviceAuthorization(decoded deviceAuthorizationResponse) error {
	switch {
	case decoded.DeviceCode == "", decoded.UserCode == "":
		return errDeviceChallenge
	case decoded.ExpiresIn <= 0, decoded.ExpiresIn > maxDeviceLifetimeSeconds:
		return errDeviceChallenge
	case decoded.Interval < minDeviceIntervalSeconds, decoded.Interval > maxDeviceIntervalSeconds:
		return errDeviceChallenge
	}
	return validateUserCode(decoded.UserCode)
}

// validateUserCode accepts the short code a user types: 4 to 32 ASCII
// letters, digits or hyphens.
func validateUserCode(code string) error {
	if len(code) < minDeviceUserCodeLength || len(code) > maxDeviceUserCodeLength {
		return errDeviceUserCode
	}
	for _, character := range code {
		if !isUserCodeCharacter(character) {
			return errDeviceUserCode
		}
	}
	return nil
}

func isUserCodeCharacter(character rune) bool {
	return character >= 'A' && character <= 'Z' ||
		character >= 'a' && character <= 'z' ||
		character >= '0' && character <= '9' ||
		character == '-'
}

// validateVerificationURL accepts only Twitch's HTTPS activation page. Only
// the user-facing code may appear in it: the device code is a bearer secret
// for the token poll, and this URL is shown on screen.
func validateVerificationURL(raw, userCode, deviceCode string) (*url.URL, error) {
	verification, err := url.Parse(raw)
	if err != nil {
		return nil, errDeviceVerificationURL
	}
	switch {
	case verification.Scheme != "https", verification.Host != deviceVerificationHost:
		return nil, errDeviceVerificationURL
	case verification.Path != deviceVerificationPath:
		return nil, errDeviceVerificationURL
	case verification.User != nil, verification.Fragment != "":
		return nil, errDeviceVerificationURL
	}
	if err := validateVerificationQuery(verification.RawQuery, userCode); err != nil {
		return nil, err
	}
	if userCode == deviceCode || strings.Contains(verification.String(), deviceCode) {
		return nil, errDeviceCodeExposed
	}
	return verification, nil
}

// validateVerificationQuery allows at most one `public` flag and one
// `device-code` that equals the user code.
func validateVerificationQuery(rawQuery, userCode string) error {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return errDeviceVerificationQuery
	}
	for key, values := range query {
		if key != deviceVerificationPublic && key != deviceVerificationCode || len(values) != 1 {
			return errDeviceVerificationParam
		}
		if key == deviceVerificationCode && values[0] != userCode {
			return errDeviceCodeMismatch
		}
		if key == deviceVerificationPublic && values[0] != "true" && values[0] != "false" {
			return errDevicePublicParam
		}
	}
	return nil
}

// validateDeviceToken requires the full token pair a device login saves: an
// access and a refresh token, bearer type, and a lifetime of at most a day.
func validateDeviceToken(decoded oauthTokenResponse) error {
	switch {
	case decoded.AccessToken == "", decoded.RefreshToken == "":
		return errDeviceTokenResponse
	case !strings.EqualFold(decoded.TokenType, "bearer"):
		return errDeviceTokenResponse
	case decoded.ExpiresIn <= 0, decoded.ExpiresIn > maxDeviceLifetimeSeconds:
		return errDeviceTokenResponse
	}
	return nil
}

// classifyDevicePollError maps a refused token poll to the next step. Twitch
// reports the poll state in `error` or, on some answers, in `message`.
func classifyDevicePollError(status int, data []byte) (devicePollAction, error) {
	var failure oauthErrorResponse
	_ = json.Unmarshal(data, &failure) // a non-JSON body leaves code empty: the status error below
	code := failure.Error
	if code == "" {
		code = failure.Message
	}
	if status == http.StatusBadRequest {
		switch code {
		case "authorization_pending":
			return devicePollRetry, nil
		case "slow_down":
			return devicePollSlowDown, nil
		case "access_denied":
			return devicePollStop, errDeviceDenied
		case "expired_token", "invalid device code":
			return devicePollStop, errDeviceExpired
		}
	}
	return devicePollStop, errors.New("device token exchange: Twitch returned HTTP " + strconv.Itoa(status))
}

// slowerDeviceInterval is the poll interval after a slow_down answer: five
// seconds more, capped at a minute.
func slowerDeviceInterval(interval time.Duration) time.Duration {
	return min(time.Minute, interval+5*time.Second)
}
