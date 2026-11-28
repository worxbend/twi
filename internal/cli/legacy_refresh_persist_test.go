package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/storage"
)

// persistRefreshedIRCCredentials and refreshedCredentialRecord are the
// second credential-persistence rule that T-050 removed from production:
// IRC refresh now always goes through runtimeauth, which persists through
// configureStoredRuntimeAuth. They live here only because
// TestPersistRefreshedIRCCredentials* in cli_test.go still call them, and
// that file belonged to an in-flight task (T-048) when T-050 landed.
// Delete this file together with those tests.
func persistRefreshedIRCCredentials(ctx context.Context, cfg config.Config, status credentialLoadStatus, refreshed auth.RefreshResult) error {
	redactor := auth.NewRedactor(
		auth.NewSecret(cfg.Twitch.OAuthToken),
		auth.NewSecret(cfg.Twitch.RefreshToken),
		auth.NewSecret(cfg.Twitch.ClientSecret),
		status.Record.AccessToken,
		status.Record.RefreshToken,
		refreshed.AccessToken,
		refreshed.RefreshToken,
	)
	if status.Store == nil {
		if status.Err != nil {
			return fmt.Errorf("%s: %s", credentialStoreUnavailableMsg, redactor.Redact(status.Err.Error()))
		}
		return errors.New(credentialStoreUnavailableMsg)
	}

	record := refreshedCredentialRecord(cfg, status.Record, refreshed)
	if err := status.Store.SaveCredentials(ctx, record); err != nil {
		return fmt.Errorf("save refreshed credentials: %s", redactor.Redact(err.Error()))
	}
	return nil
}

func refreshedCredentialRecord(cfg config.Config, base storage.CredentialRecord, refreshed auth.RefreshResult) storage.CredentialRecord {
	record := base.Clone()
	if login := strings.TrimSpace(cfg.Twitch.Username); login != "" {
		if record.Login != "" && !strings.EqualFold(record.Login, login) {
			record.UserID = ""
			record.DisplayName = ""
		}
		record.Login = login
	}
	if clientID := strings.TrimSpace(cfg.Twitch.ClientID); clientID != "" {
		record.ClientID = clientID
	}
	record.AccessToken = refreshed.AccessToken
	record.RefreshToken = refreshed.RefreshToken
	if strings.TrimSpace(refreshed.TokenType) != "" {
		record.TokenType = strings.TrimSpace(refreshed.TokenType)
	} else if strings.TrimSpace(record.TokenType) == "" {
		record.TokenType = "bearer"
	}
	if len(refreshed.Scopes) > 0 {
		record.Scopes = slices.Clone(refreshed.Scopes)
	} else if len(record.Scopes) == 0 {
		record.Scopes = auth.LoginScopes()
	}
	if !refreshed.ExpiresAt.IsZero() {
		record.ExpiresAt = refreshed.ExpiresAt
	}
	if !refreshed.RefreshedAt.IsZero() {
		record.UpdatedAt = refreshed.RefreshedAt.UTC()
	} else {
		record.UpdatedAt = time.Now().UTC()
	}
	return record
}
