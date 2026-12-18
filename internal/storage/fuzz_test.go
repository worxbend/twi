package storage_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/storage"
)

// fuzzCredentialToken stands for the tokens in a credential file. It mixes
// letters and digits, so neither fixed error text nor a version number can
// contain any 8-byte run of it.
const fuzzCredentialToken = "q7v0hzm3k9x2c8n4b6w1y5t0"

// FuzzParseCredentialFileErrorsHideTokens parses credential files whose
// token values are fuzzCredentialToken (every "TOKEN" in the input) and
// requires that an error never repeats any part of a token.
func FuzzParseCredentialFileErrorsHideTokens(f *testing.F) {
	for _, seed := range []string{
		`{"version":1,"twitch":{"access_token":"TOKEN","refresh_token":"TOKEN","expires_at":"2026-10-12T12:00:00Z"}}`,
		`{"version":1,"twitch":{"access_token":"TOKEN","access_token":"TOKEN"}}`,
		`{"version":1,"twitch":{"Access_Token":"TOKEN"}}`,
		`{"version":1,"twitch":{"access_token":"TOKEN","unknown":"TOKEN"}}`,
		`{"version":1,"twitch":{"access_token":"TOKEN"}`,
		`{"version":1,"twitch":{"access_token":TOKEN}}`,
		`{"version":1,"twitch":{"expires_at":"TOKEN"}}`,
		`{"version":1,"twitch":{"updated_at":"TOKEN","refresh_token":"TOKEN"}}`,
		`{"version":2,"twitch":{"access_token":"TOKEN"}}`,
		`{"version":"TOKEN"}`,
		"{\"version\":1,\"twitch\":{\"scopes\":[\"TOKEN\"],\"access_token\":\"TOKEN\xff\"}}",
		`{"version":1,"twitch":{"access_token":"TOKEN"}} {"TOKEN":1}`,
		"TOKEN",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, template []byte) {
		data := bytes.ReplaceAll(template, []byte("TOKEN"), []byte(fuzzCredentialToken))
		_, err := storage.ParseCredentialFile(data)
		if err == nil {
			return
		}
		for i := 0; i+8 <= len(fuzzCredentialToken); i++ {
			if strings.Contains(err.Error(), fuzzCredentialToken[i:i+8]) {
				t.Fatalf("ParseCredentialFile(%q) error %q repeats token text", data, err)
			}
		}
	})
}
