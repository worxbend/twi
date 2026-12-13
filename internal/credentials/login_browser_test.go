package credentials

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

func TestLoginServiceLearnsChallengeSecretsBeforeCallbackFails(t *testing.T) {
	t.Parallel()
	events, store, waiter := &recordedEvents{}, storagetest.NewMemoryCredentialStore(), &stubWaiter{}
	service, _ := browserService(events, store, waiter)
	service.Callback = func(_ string, state secret.Secret) (CallbackWaiter, error) {
		return nil, fmt.Errorf("bind failed for %s", state.Reveal())
	}

	_, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client", RedirectURI: "http://localhost:1/cb"})

	var failure *LoginError
	if !errors.As(err, &failure) || failure.Step != StepPrepareCallback {
		t.Fatalf("Run error = %v, want StepPrepareCallback failure", err)
	}
	for _, want := range []secret.Secret{"https://auth.example/?state=state-secret", "state-secret"} {
		if !slices.Contains(events.learned, want) {
			t.Fatalf("learned secrets = %v, want %q before Callback ran", events.learned, want.Reveal())
		}
	}
	redacted := secret.NewRedactor(events.learned...).RedactDisplay(err.Error())
	if strings.Contains(redacted, "state-secret") {
		t.Fatalf("redacted callback error leaked state: %q", redacted)
	}
}
