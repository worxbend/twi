package auth

import (
	"strings"
	"testing"
)

func TestRefreshResultRedactorHidesBothTokens(t *testing.T) {
	result := RefreshResult{
		AccessToken:  NewSecret("oauth:refreshedaccessfixture"),
		RefreshToken: NewSecret("refreshedrefreshfixture"),
	}
	got := result.Redactor().Redact("access refreshedaccessfixture refresh refreshedrefreshfixture")
	if strings.Contains(got, "refreshedaccessfixture") {
		t.Error("redacted text still contains the refreshed access token")
	}
	if strings.Contains(got, "refreshedrefreshfixture") {
		t.Error("redacted text still contains the refreshed refresh token")
	}
}
