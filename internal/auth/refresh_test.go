package auth

import (
	"github.com/worxbend/twi/internal/secret"
	"strings"
	"testing"
)

func TestRefreshResultRedactorHidesBothTokens(t *testing.T) {
	result := RefreshResult{
		AccessToken:  secret.NewSecret("oauth:refreshedaccessfixture"),
		RefreshToken: secret.NewSecret("refreshedrefreshfixture"),
	}
	got := result.Redactor().Redact("access refreshedaccessfixture refresh refreshedrefreshfixture")
	if strings.Contains(got, "refreshedaccessfixture") {
		t.Error("redacted text still contains the refreshed access token")
	}
	if strings.Contains(got, "refreshedrefreshfixture") {
		t.Error("redacted text still contains the refreshed refresh token")
	}
}
