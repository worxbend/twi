//go:build !unix

package storage

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

func TestCredentialFileFallbackDisabledOnNonUnixBuilds(t *testing.T) {
	plan, err := NewCredentialFilePlan(filepath.Join(t.TempDir(), "credentials.json"))
	if err != nil {
		t.Fatalf("NewCredentialFilePlan returned error: %v", err)
	}

	if _, err := NewCredentialFileStore(plan); !errors.Is(err, ErrUnsupportedCredentialFilePlatform) {
		t.Fatalf("NewCredentialFileStore non-Unix error = %v, want ErrUnsupportedCredentialFilePlatform", err)
	} else {
		for _, want := range []string{"disabled on non-Unix builds", "environment variables", "private flat config file"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("non-Unix error missing %q: %v", want, err)
			}
		}
	}

	if dir, err := privatefs.OpenDir(credentialPolicy(), filepath.Dir(plan.Path)); err == nil {
		_ = dir.Close()
		t.Fatal("OpenDir opened a credential directory on a non-Unix build")
	}
}
