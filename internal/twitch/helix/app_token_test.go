package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

func TestAppTokensAreClientCredentialsAndRejectUserTokenValidation(t *testing.T) {
	t.Parallel()
	userToken := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_id") != "client" || r.Form.Get("client_secret") != "fake-secret" {
				t.Error("incorrect client-credentials request")
			}
			_, _ = w.Write([]byte(`{"access_token":"fake-app","token_type":"bearer","expires_in":3600}`))
			return
		}
		if r.Header.Get("Authorization") != "OAuth fake-app" {
			t.Error("incorrect validation authorization")
		}
		if userToken {
			_, _ = w.Write([]byte(`{"client_id":"client","user_id":"unexpected-user","login":"user","expires_in":3600}`))
		} else {
			_, _ = w.Write([]byte(`{"client_id":"client","expires_in":3600}`))
		}
	}))
	defer server.Close()
	client := NewAppTokenClient(AppTokenConfig{ClientID: "client", ClientSecret: secret.NewSecret("fake-secret"), TokenURL: server.URL + "/token", ValidateURL: server.URL + "/validate"})
	token, _, err := client.Acquire(context.Background())
	if err != nil || !token.Present() {
		t.Fatal(err)
	}
	userToken = true
	if _, _, err := client.Acquire(context.Background()); err == nil || strings.Contains(err.Error(), "fake-secret") || strings.Contains(err.Error(), "fake-app") {
		t.Fatalf("user token accepted or secrets leaked: %v", err)
	}
}

func TestAppTokenExchangeNeverForwardsSecretsThroughRedirect(t *testing.T) {
	t.Parallel()
	forwarded := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = true
		t.Error("app credentials forwarded to redirect target")
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	provided := &http.Client{}
	client := NewAppTokenClient(AppTokenConfig{HTTPClient: provided, ClientID: "client", ClientSecret: secret.NewSecret("fake-redirect-secret"), TokenURL: redirect.URL})
	if _, _, err := client.Acquire(context.Background()); err == nil || strings.Contains(err.Error(), "fake-redirect-secret") {
		t.Fatalf("redirect succeeded or leaked secret: %v", err)
	}
	if forwarded {
		t.Fatal("credential endpoint redirect was followed")
	}
	if provided.CheckRedirect != nil {
		t.Fatal("constructor mutated shared caller client")
	}
}

// TestAppTokenTransportErrorsKeepCauseWithoutSecrets pins NET-009 for the
// app-token client: the fixed message stays, and the cause stays reachable.
func TestAppTokenTransportErrorsKeepCauseWithoutSecrets(t *testing.T) {
	t.Parallel()
	const credential = "fake-transport-secret"
	failing := &http.Client{Transport: oauthValidatorRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", credential, errTransportSentinel)
	})}
	client := NewAppTokenClient(AppTokenConfig{HTTPClient: failing, ClientID: "client", ClientSecret: secret.NewSecret(credential), TokenURL: "https://id.invalid/token", ValidateURL: "https://id.invalid/validate"})
	broken := NewAppTokenClient(AppTokenConfig{ClientID: "client", ClientSecret: secret.NewSecret(credential), TokenURL: "://bad", ValidateURL: "://bad"})
	acquire := func(c *AppTokenClient) error { _, _, err := c.Acquire(context.Background()); return err }
	validate := func(c *AppTokenClient) error { return c.Validate(context.Background(), secret.NewSecret(credential)) }
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"acquire request", acquire(client), errTransportSentinel},
		{"validate request", validate(client), errTransportSentinel},
		{"acquire build", acquire(broken), nil},
		{"validate build", validate(broken), nil},
	}
	for _, tc := range cases {
		if tc.err == nil {
			t.Fatalf("%s: error = nil", tc.name)
		}
		if tc.want != nil && !errors.Is(tc.err, tc.want) {
			t.Errorf("%s: error = %v, want errors.Is to reach the transport sentinel", tc.name, tc.err)
		}
		var urlErr *url.Error
		if !errors.As(tc.err, &urlErr) {
			t.Errorf("%s: error = %v, want errors.As to reach *url.Error", tc.name, tc.err)
		}
		if strings.Contains(fmt.Sprintf("%+v", tc.err), credential) {
			t.Errorf("%s: error text leaked the secret: %v", tc.name, tc.err)
		}
	}
}

func TestAppTokenDecodeErrorsPreserveCause(t *testing.T) {
	t.Parallel()
	failingBody := &http.Client{Transport: oauthValidatorRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: errorReadCloser{err: context.Canceled}}, nil
	})}
	client := NewAppTokenClient(AppTokenConfig{
		HTTPClient:   failingBody,
		ClientID:     "client",
		ClientSecret: secret.NewSecret("fake-secret"),
		TokenURL:     "https://id.invalid/token",
		ValidateURL:  "https://id.invalid/validate",
	})
	if _, _, err := client.Acquire(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Acquire decode error = %v, want context.Canceled in chain", err)
	}
	if err := client.Validate(context.Background(), secret.NewSecret("fake-app")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Validate decode error = %v, want context.Canceled in chain", err)
	}
}

func TestAppTokenClientUsesInjectedNowAndZeroValueDoesNotPanic(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"fake-app","token_type":"bearer","expires_in":1800}`))
			return
		}
		_, _ = w.Write([]byte(`{"client_id":"client","expires_in":1800}`))
	}))
	defer server.Close()

	client := NewAppTokenClient(AppTokenConfig{
		ClientID:     "client",
		ClientSecret: secret.NewSecret("fake-secret"),
		TokenURL:     server.URL + "/token",
		ValidateURL:  server.URL + "/validate",
		Now:          func() time.Time { return fixedNow },
	})
	_, expiresAt, err := client.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire error = %v", err)
	}
	if want := fixedNow.Add(1800 * time.Second); !expiresAt.Equal(want) {
		t.Fatalf("expiresAt = %v, want %v", expiresAt, want)
	}

	var zero AppTokenClient
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := zero.Acquire(ctx); err == nil {
		t.Fatal("zero AppTokenClient.Acquire = nil, want error")
	}
	if err := zero.Validate(ctx, secret.NewSecret("fake-app")); !errors.Is(err, context.Canceled) {
		t.Fatalf("zero AppTokenClient.Validate = %v, want context.Canceled", err)
	}
}
