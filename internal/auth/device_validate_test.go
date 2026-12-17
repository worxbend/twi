package auth

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

func validDeviceAuthorization() deviceAuthorizationResponse {
	return deviceAuthorizationResponse{
		DeviceCode:      "private-device",
		UserCode:        "USER-CODE",
		VerificationURI: "https://www.twitch.tv/activate?public=true&device-code=USER-CODE",
		ExpiresIn:       1800,
		Interval:        5,
	}
}

func TestValidateDeviceAuthorizationRules(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*deviceAuthorizationResponse)
		want   error
	}{
		{name: "valid", mutate: func(*deviceAuthorizationResponse) {}},
		{name: "missing device code", mutate: func(d *deviceAuthorizationResponse) { d.DeviceCode = "" }, want: errDeviceChallenge},
		{name: "missing user code", mutate: func(d *deviceAuthorizationResponse) { d.UserCode = "" }, want: errDeviceChallenge},
		{name: "zero lifetime", mutate: func(d *deviceAuthorizationResponse) { d.ExpiresIn = 0 }, want: errDeviceChallenge},
		{name: "lifetime over a day", mutate: func(d *deviceAuthorizationResponse) { d.ExpiresIn = 86401 }, want: errDeviceChallenge},
		{name: "interval under a second", mutate: func(d *deviceAuthorizationResponse) { d.Interval = 0 }, want: errDeviceChallenge},
		{name: "interval over a minute", mutate: func(d *deviceAuthorizationResponse) { d.Interval = 61 }, want: errDeviceChallenge},
		{name: "user code too short", mutate: func(d *deviceAuthorizationResponse) { d.UserCode = "ABC" }, want: errDeviceUserCode},
		{name: "user code too long", mutate: func(d *deviceAuthorizationResponse) { d.UserCode = "A123456789012345678901234567890123" }, want: errDeviceUserCode},
		{name: "user code with a space", mutate: func(d *deviceAuthorizationResponse) { d.UserCode = "USER CODE" }, want: errDeviceUserCode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			decoded := validDeviceAuthorization()
			tt.mutate(&decoded)
			if err := validateDeviceAuthorization(decoded); !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
				t.Fatalf("validateDeviceAuthorization = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateVerificationURLRules(t *testing.T) {
	for _, tt := range []struct {
		name string
		raw  string
		want error
	}{
		{name: "plain activate page", raw: "https://www.twitch.tv/activate"},
		{name: "public and user code", raw: "https://www.twitch.tv/activate?public=false&device-code=USERCODE"},
		{name: "unparsable", raw: "https://www.twitch.tv/%zz", want: errDeviceVerificationURL},
		{name: "plain http", raw: "http://www.twitch.tv/activate", want: errDeviceVerificationURL},
		{name: "other host", raw: "https://attacker.example/activate", want: errDeviceVerificationURL},
		{name: "other path", raw: "https://www.twitch.tv/login", want: errDeviceVerificationURL},
		{name: "userinfo", raw: "https://user@www.twitch.tv/activate", want: errDeviceVerificationURL},
		{name: "fragment", raw: "https://www.twitch.tv/activate#USERCODE", want: errDeviceVerificationURL},
		{name: "bad query escape", raw: "https://www.twitch.tv/activate?public=%ZZ", want: errDeviceVerificationQuery},
		{name: "unknown parameter", raw: "https://www.twitch.tv/activate?device_code=private-device", want: errDeviceVerificationParam},
		{name: "repeated parameter", raw: "https://www.twitch.tv/activate?public=true&public=false", want: errDeviceVerificationParam},
		{name: "other user code", raw: "https://www.twitch.tv/activate?device-code=OTHER", want: errDeviceCodeMismatch},
		{name: "public not a bool", raw: "https://www.twitch.tv/activate?public=yes", want: errDevicePublicParam},
		{name: "device code in path", raw: "https://www.twitch.tv/activate?public=true&device-code=USERCODE", want: errDeviceCodeExposed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deviceCode := "private-device"
			if tt.want == errDeviceCodeExposed {
				deviceCode = "true"
			}
			got, err := validateVerificationURL(tt.raw, "USERCODE", deviceCode)
			if !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
				t.Fatalf("validateVerificationURL(%q) = %v, want %v", tt.raw, err, tt.want)
			}
			if err == nil && got.String() != tt.raw {
				t.Fatalf("validateVerificationURL(%q) URL = %q, want it unchanged", tt.raw, got)
			}
		})
	}
}

func TestValidateVerificationURLRejectsUserCodeEqualToDeviceCode(t *testing.T) {
	if _, err := validateVerificationURL("https://www.twitch.tv/activate", "SAMECODE", "SAMECODE"); !errors.Is(err, errDeviceCodeExposed) {
		t.Fatalf("validateVerificationURL = %v, want %v", err, errDeviceCodeExposed)
	}
}

func TestValidateDeviceTokenRules(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	valid := TokenSet{AccessToken: "access", RefreshToken: "refresh", TokenType: "bearer", ExpiresAt: now.Add(time.Hour)}
	for _, tt := range []struct {
		name   string
		mutate func(*TokenSet)
		want   error
	}{
		{name: "valid", mutate: func(*TokenSet) {}},
		{name: "token type case-insensitive", mutate: func(d *TokenSet) { d.TokenType = "Bearer" }},
		{name: "lifetime of exactly a day", mutate: func(d *TokenSet) { d.ExpiresAt = now.Add(24 * time.Hour) }},
		{name: "missing access token", mutate: func(d *TokenSet) { d.AccessToken = "" }, want: errDeviceTokenResponse},
		{name: "missing refresh token", mutate: func(d *TokenSet) { d.RefreshToken = "" }, want: errDeviceTokenResponse},
		{name: "not a bearer token", mutate: func(d *TokenSet) { d.TokenType = "mac" }, want: errDeviceTokenResponse},
		{name: "no lifetime", mutate: func(d *TokenSet) { d.ExpiresAt = time.Time{} }, want: errDeviceTokenResponse},
		{name: "lifetime over a day", mutate: func(d *TokenSet) { d.ExpiresAt = now.Add(24*time.Hour + time.Second) }, want: errDeviceTokenResponse},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tokens := valid
			tt.mutate(&tokens)
			if err := validateDeviceToken(tokens, now); !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
				t.Fatalf("validateDeviceToken = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestClassifyDevicePollError(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		body       string
		wantAction devicePollAction
		wantText   string
	}{
		{name: "pending as message", status: http.StatusBadRequest, body: `{"message":"authorization_pending"}`, wantAction: devicePollRetry},
		{name: "pending as error", status: http.StatusBadRequest, body: `{"error":"authorization_pending"}`, wantAction: devicePollRetry},
		{name: "slow down", status: http.StatusBadRequest, body: `{"error":"slow_down"}`, wantAction: devicePollSlowDown},
		{name: "denied", status: http.StatusBadRequest, body: `{"message":"access_denied"}`, wantAction: devicePollStop, wantText: "device authorization denied by user"},
		{name: "expired token", status: http.StatusBadRequest, body: `{"error":"expired_token"}`, wantAction: devicePollStop, wantText: "device authorization expired; restart login"},
		{name: "invalid device code", status: http.StatusBadRequest, body: `{"message":"invalid device code"}`, wantAction: devicePollStop, wantText: "device authorization expired; restart login"},
		{name: "unknown 400", status: http.StatusBadRequest, body: `{"message":"private-device"}`, wantAction: devicePollStop, wantText: "device token exchange: Twitch returned HTTP 400"},
		{name: "pending outside 400", status: http.StatusUnauthorized, body: `{"message":"authorization_pending"}`, wantAction: devicePollStop, wantText: "device token exchange: Twitch returned HTTP 401"},
		{name: "not json", status: http.StatusBadGateway, body: `<html>`, wantAction: devicePollStop, wantText: "device token exchange: Twitch returned HTTP 502"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			redactor := secret.NewRedactor(secret.NewSecret("private-device"))
			action, err := classifyDevicePollError(newTokenStatusError(tt.status, []byte(tt.body)), redactor)
			if action != tt.wantAction {
				t.Fatalf("action = %v, want %v", action, tt.wantAction)
			}
			if tt.wantText == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Error() != tt.wantText {
				t.Fatalf("err = %v, want %q", err, tt.wantText)
			}
			if strings.HasPrefix(tt.wantText, "device token exchange:") {
				status, ok := errors.AsType[*TokenStatusError](err)
				if !ok || status.Status != tt.status {
					t.Fatalf("errors.AsType[*TokenStatusError](err) = %v, want status %d", status, tt.status)
				}
				if strings.Contains(status.Code, "private-device") || strings.Contains(status.Detail, "private-device") {
					t.Fatalf("status error leaked device code: %#v", status)
				}
			}
		})
	}
}
