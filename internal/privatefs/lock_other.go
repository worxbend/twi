//go:build !unix

package privatefs

import (
	"context"
	"errors"
	"fmt"
)

// acquireLock fails on non-unix builds, which have no flock (ADR 0013).
func acquireLock(_ context.Context, path string) (func(), error) {
	return nil, fmt.Errorf("lock %s: %w", path, errors.ErrUnsupported)
}
