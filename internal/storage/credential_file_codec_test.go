package storage

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestCredentialFileMarshalIsExplicitRevealPath(t *testing.T) {
	record := credentialFixture()

	data, err := MarshalCredentialFile(record)
	if err != nil {
		t.Fatalf("MarshalCredentialFile returned error: %v", err)
	}
	got := string(data)
	for _, want := range []struct {
		name string
		text string
	}{
		{name: "version", text: `"version": 1`},
		{name: "access token field", text: `"access_token": "oauth:access-secret"`},
		{name: "refresh token field", text: `"refresh_token": "refresh-secret"`},
		{name: "scope list", text: `"scopes": [`},
		{name: "chat read scope", text: `"chat:read"`},
		{name: "chat edit scope", text: `"chat:edit"`},
	} {
		if !strings.Contains(got, want.text) {
			t.Fatalf("credential file missing %s", want.name)
		}
	}
	if strings.Contains(got, "<redacted>") {
		t.Fatal("credential file used redacted token values")
	}

	parsed, err := ParseCredentialFile(data)
	if err != nil {
		t.Fatalf("ParseCredentialFile returned error: %v", err)
	}
	if parsed.AccessToken.Reveal() != record.AccessToken.Reveal() {
		t.Fatal("parsed access token did not round-trip")
	}
	if parsed.RefreshToken.Reveal() != record.RefreshToken.Reveal() {
		t.Fatal("parsed refresh token did not round-trip")
	}
	if !reflect.DeepEqual(parsed.Scopes, record.Scopes) {
		t.Fatalf("parsed scopes = %#v, want %#v", parsed.Scopes, record.Scopes)
	}
}

func TestParseCredentialFileRejectsUnsupportedFormatAndUnknownFields(t *testing.T) {
	if _, err := ParseCredentialFile([]byte(`{"version":2,"twitch":{}}`)); !errors.Is(err, ErrUnsupportedCredentialFileFormat) {
		t.Fatalf("ParseCredentialFile version error = %v, want ErrUnsupportedCredentialFileFormat", err)
	}
	if _, err := ParseCredentialFile([]byte(`{"version":1,"twitch":{},"access_token":"oauth:secret"}`)); !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("ParseCredentialFile unknown field error = %v, want ErrMalformedCredentialFile", err)
	} else if strings.Contains(err.Error(), "oauth:secret") {
		t.Fatalf("ParseCredentialFile error leaked unknown field value: %v", err)
	}

	if _, err := ParseCredentialFile([]byte(`{"version":1,"twitch":{"access_token":123}}`)); !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("ParseCredentialFile type mismatch error = %v, want ErrMalformedCredentialFile", err)
	}

	if _, err := ParseCredentialFile([]byte(`{"version":1,"twitch":{"expires_at":"oauth:timestamp-secret"}}`)); !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("ParseCredentialFile malformed timestamp error = %v, want ErrMalformedCredentialFile", err)
	} else if strings.Contains(err.Error(), "oauth:timestamp-secret") || strings.Contains(err.Error(), "timestamp-secret") {
		t.Fatal("ParseCredentialFile timestamp error leaked raw value")
	}

	if _, err := ParseCredentialFile([]byte(`{"version":1,"twitch":{"updated_at":"bad-updated-secret"}}`)); !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("ParseCredentialFile malformed updated_at error = %v, want ErrMalformedCredentialFile", err)
	} else if strings.Contains(err.Error(), "bad-updated-secret") {
		t.Fatal("ParseCredentialFile updated_at error leaked raw value")
	}
}

// The credential file is twi's own output, so a file twi would not write is
// malformed. encoding/json v1 read a repeated member as its last copy and
// matched names case-insensitively, so a file holding two access tokens, or
// an "Access_Token" a hand edit left behind, loaded one of them silently.
func TestParseCredentialFileRejectsDuplicateAndCaseVariantMembers(t *testing.T) {
	for name, data := range map[string]string{
		"duplicate token":      `{"version":1,"twitch":{"access_token":"oauth:first-secret","access_token":"oauth:second-secret"}}`,
		"duplicate version":    `{"version":1,"version":1,"twitch":{}}`,
		"case-variant token":   `{"version":1,"twitch":{"Access_Token":"oauth:variant-secret"}}`,
		"case-variant version": `{"VERSION":1,"twitch":{}}`,
		"invalid UTF-8":        "{\"version\":1,\"twitch\":{\"login\":\"viewer\xff\"}}",
	} {
		_, err := ParseCredentialFile([]byte(data))
		if !errors.Is(err, ErrMalformedCredentialFile) {
			t.Errorf("%s: ParseCredentialFile error = %v, want ErrMalformedCredentialFile", name, err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: ParseCredentialFile error leaked a value: %v", name, err)
		}
	}
}
