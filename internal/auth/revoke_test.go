package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/secret"
)

// fakeAnswer is one canned id.twitch.tv response.
type fakeAnswer struct {
	status int
	body   string
}

var (
	revokeOK          = fakeAnswer{status: http.StatusOK}
	revokeInvalid     = fakeAnswer{status: http.StatusBadRequest, body: `{"status":400,"message":"Invalid token"}`}
	refreshOK         = fakeAnswer{status: http.StatusOK, body: `{"access_token":"fresh-access","refresh_token":"fresh-refresh","token_type":"bearer"}`}
	refreshInvalid    = fakeAnswer{status: http.StatusBadRequest, body: `{"error":"Bad Request","status":400,"message":"Invalid refresh token"}`}
	refreshNeedSecret = fakeAnswer{status: http.StatusForbidden, body: `{"status":403,"message":"invalid client secret"}`}
)

// fakeIDServer is an id.twitch.tv stand-in. /revoke serves its answers in
// order and repeats the last; /token always serves one. It records the token
// of every revoke and the form of every token grant.
type fakeIDServer struct {
	mu      sync.Mutex
	revoke  []fakeAnswer
	token   fakeAnswer
	revoked []string
	grants  []url.Values
}

func newFakeIDServer(t *testing.T, token fakeAnswer, revoke ...fakeAnswer) (*fakeIDServer, TokenEndpoint) {
	t.Helper()
	fake := &fakeIDServer{revoke: revoke, token: token}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	return fake, TokenEndpoint{URL: server.URL + "/token", RevokeURL: server.URL + "/revoke"}
}

func (f *fakeIDServer) serve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	answer := f.token
	if r.URL.Path == "/revoke" {
		answer = f.revoke[min(len(f.revoked), len(f.revoke)-1)]
		f.revoked = append(f.revoked, r.PostForm.Get("token"))
	} else {
		f.grants = append(f.grants, r.PostForm)
	}
	f.mu.Unlock()
	w.WriteHeader(answer.status)
	fmt.Fprint(w, answer.body)
}

func (f *fakeIDServer) requests() (revoked []string, grants []url.Values) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revoked, f.grants
}

func liveCredential() Credential {
	return Credential{Login: "viewer", Client: ClientApp{ID: "client-id"}, Access: "access", Refresh: "refresh"}
}

func TestRevokePostsClientIDAndToken(t *testing.T) {
	t.Parallel()
	server, form := recordedForm(t, "")

	err := TokenEndpoint{RevokeURL: server.URL}.Revoke(context.Background(), "client-id", secret.NewSecret("access-token"))

	if err != nil {
		t.Fatalf("Revoke error = %v", err)
	}
	if want := (url.Values{"client_id": {"client-id"}, "token": {"access-token"}}); !reflect.DeepEqual(*form, want) {
		t.Fatalf("form = %v, want %v", *form, want)
	}
}

// A token saved after a refresh is in its IRC form; Twitch's revoke endpoint
// wants the bare token and calls the prefixed one invalid.
func TestRevokeSendsTheBareAccessToken(t *testing.T) {
	t.Parallel()
	for _, token := range []string{"oauth:access-token", "OAuth:access-token", " oauth: access-token "} {
		server, form := recordedForm(t, "")

		err := TokenEndpoint{RevokeURL: server.URL}.Revoke(context.Background(), "client-id", secret.NewSecret(token))

		if err != nil {
			t.Fatalf("Revoke(%q) error = %v", token, err)
		}
		if got := form.Get("token"); got != "access-token" {
			t.Fatalf("Revoke(%q) posted token %q, want the bare access-token", token, got)
		}
	}
}

func TestRevokeDefaultsToTwitchProduction(t *testing.T) {
	t.Parallel()
	if got := (TokenEndpoint{}).revokeURL(); got != "https://id.twitch.tv/oauth2/revoke" {
		t.Fatalf("revokeURL() = %q", got)
	}
}

func TestRevokeGrant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		credential  Credential
		revoke      []fakeAnswer
		token       fakeAnswer
		want        GrantRevocation
		wantRevoked []string
	}{
		{name: "live access token is revoked", credential: liveCredential(), revoke: []fakeAnswer{revokeOK}, want: GrantRevoked, wantRevoked: []string{"access"}},
		{name: "expired access token is refreshed, then the fresh one revoked", credential: liveCredential(), revoke: []fakeAnswer{revokeInvalid, revokeOK}, token: refreshOK, want: GrantRevoked, wantRevoked: []string{"access", "fresh-access"}},
		{name: "expired access and dead refresh token were already invalid", credential: liveCredential(), revoke: []fakeAnswer{revokeInvalid}, token: refreshInvalid, want: GrantAlreadyInvalid, wantRevoked: []string{"access"}},
		{name: "expired access token without a refresh token was already invalid", credential: Credential{Client: ClientApp{ID: "client-id"}, Access: "access"}, revoke: []fakeAnswer{revokeInvalid}, want: GrantAlreadyInvalid, wantRevoked: []string{"access"}},
		{name: "refresh token alone is redeemed, then revoked", credential: Credential{Client: ClientApp{ID: "client-id"}, Refresh: "refresh"}, revoke: []fakeAnswer{revokeOK}, token: refreshOK, want: GrantRevoked, wantRevoked: []string{"fresh-access"}},
		{name: "no token at all leaves nothing to revoke", credential: Credential{Client: ClientApp{ID: "client-id"}}, revoke: []fakeAnswer{revokeOK}, want: GrantAlreadyInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fake, endpoint := newFakeIDServer(t, tt.token, tt.revoke...)

			got, err := endpoint.RevokeGrant(context.Background(), tt.credential)

			if err != nil || got != tt.want {
				t.Fatalf("RevokeGrant = (%v, %v), want (%v, nil)", got, err, tt.want)
			}
			if revoked, _ := fake.requests(); !reflect.DeepEqual(revoked, tt.wantRevoked) {
				t.Fatalf("revoked tokens = %q, want %q", revoked, tt.wantRevoked)
			}
		})
	}
}

func TestRevokeGrantRefreshSendsTheClientSecret(t *testing.T) {
	t.Parallel()
	fake, endpoint := newFakeIDServer(t, refreshOK, revokeInvalid, revokeOK)
	credential := liveCredential()
	credential.Client.Secret = "client-secret"

	if _, err := endpoint.RevokeGrant(context.Background(), credential); err != nil {
		t.Fatalf("RevokeGrant error = %v", err)
	}
	if _, grants := fake.requests(); len(grants) != 1 || grants[0].Get("refresh_token") != "refresh" || grants[0].Get("client_secret") != "client-secret" {
		t.Fatalf("refresh grants = %v", grants)
	}
}

func TestRevokeGrantFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		revoke     []fakeAnswer
		token      fakeAnswer
		wantStatus int
	}{
		{name: "revoke endpoint fails", revoke: []fakeAnswer{{status: http.StatusInternalServerError}}, wantStatus: http.StatusInternalServerError},
		{name: "unknown client", revoke: []fakeAnswer{{status: http.StatusNotFound, body: `{"status":404,"message":"client does not exist"}`}}, wantStatus: http.StatusNotFound},
		{name: "a 400 that does not say the token is invalid", revoke: []fakeAnswer{{status: http.StatusBadRequest, body: `{"status":400,"message":"missing client id"}`}}, wantStatus: http.StatusBadRequest},
		{name: "refresh refused for another reason", revoke: []fakeAnswer{revokeInvalid}, token: refreshNeedSecret, wantStatus: http.StatusForbidden},
		{name: "refresh refused with an unexplained 400", revoke: []fakeAnswer{revokeInvalid}, token: fakeAnswer{status: http.StatusBadRequest, body: `{"status":400,"message":"missing client secret"}`}, wantStatus: http.StatusBadRequest},
		{name: "fresh access token refused", revoke: []fakeAnswer{revokeInvalid, {status: http.StatusServiceUnavailable}}, token: refreshOK, wantStatus: http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, endpoint := newFakeIDServer(t, tt.token, tt.revoke...)

			_, err := endpoint.RevokeGrant(context.Background(), liveCredential())

			var refusal *TokenStatusError
			if !errors.As(err, &refusal) || refusal.Status != tt.wantStatus {
				t.Fatalf("RevokeGrant error = %v, want a HTTP %d refusal", err, tt.wantStatus)
			}
		})
	}
}

func TestRevokeGrantRefusesARefreshWithoutAnAccessToken(t *testing.T) {
	t.Parallel()
	_, endpoint := newFakeIDServer(t, fakeAnswer{status: http.StatusOK, body: `{"refresh_token":"fresh-refresh"}`}, revokeInvalid)

	if _, err := endpoint.RevokeGrant(context.Background(), liveCredential()); !errors.Is(err, ErrTokenResponseInvalid) {
		t.Fatalf("RevokeGrant error = %v, want ErrTokenResponseInvalid", err)
	}
}

func TestRevokeGrantNeedsAClientID(t *testing.T) {
	t.Parallel()
	fake, endpoint := newFakeIDServer(t, refreshOK, revokeOK)

	_, err := endpoint.RevokeGrant(context.Background(), Credential{Client: ClientApp{ID: " "}, Access: "access", Refresh: "refresh"})

	revoked, grants := fake.requests()
	if !errors.Is(err, ErrRevokeNeedsClientID) || len(revoked) != 0 || len(grants) != 0 {
		t.Fatalf("RevokeGrant error = %v, revoked %q, grants %v; want ErrRevokeNeedsClientID and no request", err, revoked, grants)
	}
}

func TestRevokeGrantReportsANetworkFailure(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	_, err := TokenEndpoint{RevokeURL: server.URL}.RevokeGrant(context.Background(), liveCredential())

	var refusal *TokenStatusError
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("RevokeGrant error = %v, want a transport failure", err)
	}
}

// An endpoint that echoes the request never puts a token in the error text.
func TestRevokeGrantErrorsNeverCarryTokens(t *testing.T) {
	t.Parallel()
	echo := fakeAnswer{status: http.StatusBadRequest, body: `{"status":400,"message":"bad tok-access tok-refresh fresh-access tok-secret"}`}
	tests := []struct {
		name         string
		token        fakeAnswer
		revoke       []fakeAnswer
		wantRedacted []string
	}{
		{name: "revoke echoes", token: refreshOK, revoke: []fakeAnswer{echo}, wantRedacted: []string{"tok-access", "tok-refresh", "tok-secret"}},
		{name: "refresh echoes", token: echo, revoke: []fakeAnswer{revokeInvalid}, wantRedacted: []string{"tok-access", "tok-refresh", "tok-secret"}},
		{name: "second revoke echoes", token: refreshOK, revoke: []fakeAnswer{revokeInvalid, echo}, wantRedacted: []string{"tok-access", "tok-refresh", "fresh-access", "tok-secret"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, endpoint := newFakeIDServer(t, tt.token, tt.revoke...)
			credential := Credential{Client: ClientApp{ID: "client-id", Secret: "tok-secret"}, Access: "tok-access", Refresh: "tok-refresh"}

			_, err := endpoint.RevokeGrant(context.Background(), credential)

			if err == nil {
				t.Fatal("RevokeGrant succeeded against an echoing refusal")
			}
			for _, token := range []string{"tok-access", "tok-refresh", "fresh-access", "tok-secret"} {
				if text := fmt.Sprintf("%v %+v", err, err); strings.Contains(text, token) {
					t.Fatalf("error %q carries %q", text, token)
				}
			}
			var refusal *TokenStatusError
			if !errors.As(err, &refusal) || refusal.Status != http.StatusBadRequest {
				t.Fatalf("errors.As(err, *TokenStatusError) = %v, want HTTP 400", refusal)
			}
			for _, token := range tt.wantRedacted {
				if strings.Contains(refusal.Code+" "+refusal.Detail, token) {
					t.Fatalf("refusal %#v leaked %q", refusal, token)
				}
			}
		})
	}
}

func TestRevokeGrantRedactsTransportAndReadErrorsPreservingUnwrap(t *testing.T) {
	t.Parallel()
	causeSentinel := errors.New("dial tok-\x1baccess tok-refresh fresh-\x1baccess fresh-refresh tok-secret")
	credential := Credential{
		Client:  ClientApp{ID: "client-id", Secret: "tok-secret"},
		Access:  "tok-access",
		Refresh: "tok-refresh",
	}
	for _, tt := range revokeErrorTransportCases(causeSentinel) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			endpoint := TokenEndpoint{
				URL:       "https://id.example/token",
				RevokeURL: "https://id.example/revoke",
				Client:    &http.Client{Transport: oauthRoundTripFunc(tt.transport)},
			}
			_, err := endpoint.RevokeGrant(context.Background(), credential)
			if !errors.Is(err, tt.wantCause) {
				t.Fatalf("RevokeGrant error = %v, want errors.Is(_, %v)", err, tt.wantCause)
			}
			text := fmt.Sprintf("%v %+v %#v", err, err, err)
			for _, leaked := range tt.wantRedacted {
				if strings.Contains(text, leaked) {
					t.Fatalf("error %q carries %q", text, leaked)
				}
			}
		})
	}
}

type revokeErrorCase struct {
	name         string
	transport    func(*http.Request) (*http.Response, error)
	wantCause    error
	wantRedacted []string
}

func revokeErrorTransportCases(causeSentinel error) []revokeErrorCase {
	savedSecrets := []string{"tok-access", "tok-refresh", "tok-secret", "\x1b"}
	allSecrets := []string{"tok-access", "tok-refresh", "fresh-access", "fresh-refresh", "tok-secret", "\x1b"}
	readErrResp := func(req *http.Request, status int) *http.Response {
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: errReadCloser{err: causeSentinel}, Request: req}
	}
	return []revokeErrorCase{
		{
			name:         "revoke transport error echoes saved tokens",
			transport:    func(*http.Request) (*http.Response, error) { return nil, causeSentinel },
			wantCause:    causeSentinel,
			wantRedacted: savedSecrets,
		},
		{
			name: "refresh body read error echoes saved tokens",
			transport: func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/revoke") {
					return fakeHTTPResponse(req, revokeInvalid), nil
				}
				return readErrResp(req, http.StatusOK), nil
			},
			wantCause:    ErrTokenResponseUnreadable,
			wantRedacted: savedSecrets,
		},
		{
			name: "second revoke transport error echoes saved and minted tokens",
			transport: func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/token") {
					return fakeHTTPResponse(req, refreshOK), nil
				}
				if body, _ := io.ReadAll(req.Body); strings.Contains(string(body), "fresh-access") {
					return nil, causeSentinel
				}
				return fakeHTTPResponse(req, revokeInvalid), nil
			},
			wantCause:    causeSentinel,
			wantRedacted: allSecrets,
		},
		{
			name: "second revoke body read error echoes saved and minted tokens",
			transport: func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/token") {
					return fakeHTTPResponse(req, refreshOK), nil
				}
				if body, _ := io.ReadAll(req.Body); strings.Contains(string(body), "fresh-access") {
					return readErrResp(req, http.StatusInternalServerError), nil
				}
				return fakeHTTPResponse(req, revokeInvalid), nil
			},
			wantCause:    ErrTokenResponseUnreadable,
			wantRedacted: allSecrets,
		},
	}
}

func fakeHTTPResponse(req *http.Request, answer fakeAnswer) *http.Response {
	return &http.Response{
		StatusCode: answer.status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(answer.body)),
		Request:    req,
	}
}
