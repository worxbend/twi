package producer

import (
	"errors"
	"fmt"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

// storeFailure stands in for auth.ErrCredentialStore, which producer cannot
// import: it reports LocalFailure.
type storeFailure struct{}

func (storeFailure) Error() string      { return "private credential store failure" }
func (storeFailure) LocalFailure() bool { return true }

func TestClassifyAuthError(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want Outcome
	}{
		{"credential store", fmt.Errorf("reload: %w", storeFailure{}), OutcomeLocalFailure},
		{"store before auth failure", errors.Join(twitch.ErrAuthFailed, storeFailure{}), OutcomeLocalFailure},
		{"refused credential", fmt.Errorf("validate: %w", twitch.ErrAuthFailed), OutcomeAuthFailed},
		{"anything else", errors.New("timeout"), OutcomeUnavailable},
	} {
		if got := ClassifyAuthError(tt.err); got != tt.want {
			t.Errorf("%s: ClassifyAuthError = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestAuthValidationDropCodeMapsNonAuthOutcomes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		outcome Outcome
		want    string
	}{
		{OutcomeAuthFailed, "auth_scope_missing"},
		{OutcomeLocalFailure, "credentials_error"},
		{OutcomeUnavailable, "auth_unavailable"},
	} {
		if got := authValidationDropCode(tt.outcome); got != tt.want {
			t.Errorf("authValidationDropCode(%v) = %q, want %q", tt.outcome, got, tt.want)
		}
	}
}
