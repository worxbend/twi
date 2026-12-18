package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

// recordingSink is a credentials.SecretSink that keeps every secret it
// learns, without its oauth: prefix.
type recordingSink struct {
	mu      sync.Mutex
	learned []string
}

func (s *recordingSink) AddSecrets(secrets ...secret.Secret) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, value := range secrets {
		s.learned = append(s.learned, strings.TrimPrefix(value.Reveal(), "oauth:"))
	}
}

func (s *recordingSink) knows(value string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.learned, value)
}

// A user-token delivery, the one chat --allow-send opens, registers its
// starting credentials and every token its manager installs on
// DeliverySettings.Secrets, as a reader does: a refresh grant's tokens and
// saved tokens another process wrote. Twitch rejects the starting token here,
// so opening the delivery rotates it.
func TestNewProducerDeliveryRegistersInstalledTokensOnSecrets(t *testing.T) {
	t.Parallel()
	const startAccess, startRefresh, clientSecret = "startaccessfixture", "startrefreshfixture", "clientsecretfixture"
	const grantedAccess, grantedRefresh = "grantedaccessfixture", "grantedrefreshfixture"
	const adoptedAccess, adoptedRefresh = "adoptedaccessfixture", "adoptedrefreshfixture"
	for _, tt := range []struct {
		name   string
		status func(t *testing.T) credentials.Resolution
		tokens []string
	}{
		{name: "refresh grant", status: func(*testing.T) credentials.Resolution { return credentials.Resolution{} }, tokens: []string{grantedAccess, grantedRefresh}},
		{name: "saved by another process", status: func(t *testing.T) credentials.Resolution {
			store := storagetest.NewMemoryCredentialStore()
			if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "bot", ClientID: "client", AccessToken: adoptedAccess, RefreshToken: adoptedRefresh}); err != nil {
				t.Fatal(err)
			}
			return credentials.Resolution{Source: credentials.SourceStore, Store: store}
		}, tokens: []string{adoptedAccess, adoptedRefresh}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"expires_in":3600,"token_type":"bearer"}`, grantedAccess, grantedRefresh)
			})
			mux.HandleFunc("GET /validate", func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.Header.Get("Authorization"), startAccess) {
					w.WriteHeader(http.StatusUnauthorized)
					fmt.Fprint(w, `{"status":401,"message":"invalid access token"}`)
					return
				}
				fmt.Fprint(w, `{"client_id":"client","login":"bot","user_id":"1","scopes":["user:write:chat"],"expires_in":3600}`)
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			w := testState(t)
			w.endpoints.oauthToken, w.endpoints.oauthValidate = server.URL+"/token", server.URL+"/validate"
			cfg := config.Default()
			cfg.Twitch = config.TwitchConfig{Username: "bot", ClientID: "client", ClientSecret: clientSecret, OAuthToken: "oauth:" + startAccess, RefreshToken: startRefresh}
			sink := &recordingSink{}
			settings := cli.DeliverySettings{Transport: automation.TransportHelix, Auth: "user", ConnectTimeout: 5 * time.Second, RequestTimeout: 5 * time.Second, Secrets: sink}

			delivery, err := w.newProducerDelivery(context.Background(), cfg, tt.status(t), settings)

			if err != nil {
				t.Fatalf("newProducerDelivery returned error: %v", err)
			}
			defer delivery.Close()
			for _, token := range append([]string{startAccess, startRefresh, clientSecret}, tt.tokens...) {
				if !sink.knows(token) {
					t.Errorf("secret sink did not learn %s", strings.TrimSuffix(token, "fixture"))
				}
			}
		})
	}
}
