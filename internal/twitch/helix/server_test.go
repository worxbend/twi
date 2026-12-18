package helix

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

// wantRequest is what helixServer checks on every request it serves. An empty
// method is not checked. Each listed header must equal its value; "" means
// the header is absent or empty. Each listed query key must carry exactly its
// values in order; a key listed with no values must be absent. Unlisted
// headers and query keys are ignored.
type wantRequest struct {
	method string
	header map[string]string
	query  url.Values
}

// authHeaders is what a client built with ClientID "client-id" and OAuthToken
// "oauth:access-token" sends.
var authHeaders = map[string]string{"Client-Id": "client-id", "Authorization": "Bearer access-token"}

// helixServer serves respond behind a check of want. A request that does not
// match is reported with t.Errorf and answered 400, so the client under test
// fails too. The server closes when the test ends.
func helixServer(t *testing.T, want wantRequest, respond http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mismatch := want.mismatch(r); mismatch != "" {
			t.Errorf("%s %s: %s", r.Method, r.URL.Path, mismatch)
			http.Error(w, mismatch, http.StatusBadRequest)
			return
		}
		respond(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

// mismatch describes the first way r differs from want, or returns "".
func (want wantRequest) mismatch(r *http.Request) string {
	if want.method != "" && r.Method != want.method {
		return fmt.Sprintf("method = %s, want %s", r.Method, want.method)
	}
	for _, name := range slices.Sorted(maps.Keys(want.header)) {
		if got := r.Header.Get(name); got != want.header[name] {
			return fmt.Sprintf("%s = %q, want %q", name, got, want.header[name])
		}
	}
	query := r.URL.Query()
	for _, key := range slices.Sorted(maps.Keys(want.query)) {
		if got := query[key]; !slices.Equal(got, want.query[key]) {
			return fmt.Sprintf("query %s = %q, want %q", key, got, want.query[key])
		}
	}
	return ""
}

// reply answers every request with status and body.
func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
}

func TestWantRequestMismatch(t *testing.T) {
	t.Parallel()
	want := wantRequest{
		method: http.MethodGet,
		header: map[string]string{"Client-Id": "client-id"},
		query:  url.Values{"id": {"1", "2"}, "after": nil},
	}
	for _, tc := range []struct {
		name, method, target, clientID string
		match                          bool
	}{
		{"exact", http.MethodGet, "/?id=1&id=2", "client-id", true},
		{"unlisted query keys are ignored", http.MethodGet, "/?id=1&id=2&first=20", "client-id", true},
		{"wrong method", http.MethodPost, "/?id=1&id=2", "client-id", false},
		{"wrong header", http.MethodGet, "/?id=1&id=2", "other", false},
		{"missing header", http.MethodGet, "/?id=1&id=2", "", false},
		{"missing value", http.MethodGet, "/?id=1", "client-id", false},
		{"extra value", http.MethodGet, "/?id=1&id=2&id=3", "client-id", false},
		{"values out of order", http.MethodGet, "/?id=2&id=1", "client-id", false},
		{"key listed with no values is present", http.MethodGet, "/?id=1&id=2&after=x", "client-id", false},
	} {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		if tc.clientID != "" {
			r.Header.Set("Client-Id", tc.clientID)
		}
		if got := want.mismatch(r); (got == "") != tc.match {
			t.Errorf("%s: mismatch = %q, want match %v", tc.name, got, tc.match)
		}
	}
}
