package storage

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

const maxCredentialFileBytes = 1 << 20

// MarshalCredentialFile encodes the raw fallback credential file. This is the
// storage-owned reveal path for secret.Secret values; callers must not use it for
// diagnostics, logs, or user-facing output.
func MarshalCredentialFile(record auth.SavedCredential) ([]byte, error) {
	data, err := json.MarshalIndent(credentialFileFromRecord(record), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ParseCredentialFile decodes the fallback credential file format without
// exposing token values in errors. twi writes the file itself, so it is
// read strictly with encoding/json/v2: exactly one JSON value in valid UTF-8,
// member names matched exactly, and a duplicate, case-variant or unknown
// member rejected as malformed rather than silently picked or dropped.
func ParseCredentialFile(data []byte) (auth.SavedCredential, error) {
	var file credentialFileRecord
	if err := jsonv2.Unmarshal(data, &file, jsonv2.RejectUnknownMembers(true)); err != nil {
		return auth.SavedCredential{}, fmt.Errorf("%w: invalid JSON", ErrMalformedCredentialFile)
	}
	if file.Version != CredentialFileRecordVersion {
		return auth.SavedCredential{}, fmt.Errorf("%w: %d", ErrUnsupportedCredentialFileFormat, file.Version)
	}
	return file.toRecord()
}

type credentialFileRecord struct {
	Version int                  `json:"version"`
	Twitch  credentialFileTwitch `json:"twitch"`
}

type credentialFileTwitch struct {
	UserID       string   `json:"user_id,omitempty"`
	Login        string   `json:"login,omitempty"`
	DisplayName  string   `json:"display_name,omitempty"`
	ClientID     string   `json:"client_id,omitempty"`
	AccessToken  string   `json:"access_token,omitempty"`
	RefreshToken string   `json:"refresh_token,omitempty"`
	TokenType    string   `json:"token_type,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	ExpiresAt    string   `json:"expires_at,omitempty"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

func credentialFileFromRecord(record auth.SavedCredential) credentialFileRecord {
	return credentialFileRecord{
		Version: CredentialFileRecordVersion,
		Twitch: credentialFileTwitch{
			UserID:       record.UserID,
			Login:        record.Login,
			DisplayName:  record.DisplayName,
			ClientID:     record.ClientID,
			AccessToken:  record.AccessToken.Reveal(),
			RefreshToken: record.RefreshToken.Reveal(),
			TokenType:    record.TokenType,
			Scopes:       auth.ScopeValues(record.Scopes),
			ExpiresAt:    formatCredentialTime(record.ExpiresAt),
			UpdatedAt:    formatCredentialTime(record.UpdatedAt),
		},
	}
}

func (f credentialFileRecord) toRecord() (auth.SavedCredential, error) {
	expiresAt, err := parseCredentialTime("expires_at", f.Twitch.ExpiresAt)
	if err != nil {
		return auth.SavedCredential{}, err
	}
	updatedAt, err := parseCredentialTime("updated_at", f.Twitch.UpdatedAt)
	if err != nil {
		return auth.SavedCredential{}, err
	}
	return auth.SavedCredential{
		UserID:       f.Twitch.UserID,
		Login:        f.Twitch.Login,
		DisplayName:  f.Twitch.DisplayName,
		ClientID:     f.Twitch.ClientID,
		AccessToken:  secret.NewSecret(f.Twitch.AccessToken),
		RefreshToken: secret.NewSecret(f.Twitch.RefreshToken),
		TokenType:    f.Twitch.TokenType,
		Scopes:       auth.Scopes(f.Twitch.Scopes...),
		ExpiresAt:    expiresAt,
		UpdatedAt:    updatedAt,
	}, nil
}

func formatCredentialTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339Nano)
}

func parseCredentialTime(field, value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid credential %s", ErrMalformedCredentialFile, field)
	}
	return parsed, nil
}
