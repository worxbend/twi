package account

import (
	"context"
	"io"
)

// contextReader owns its temporary buffer so cancellation cannot race caller reuse.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

type readResult struct {
	n   int
	err error
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	owned := make([]byte, len(p))
	result := make(chan readResult, 1)
	go func() { n, err := r.reader.Read(owned); result <- readResult{n, err} }()
	select {
	case v := <-result:
		copy(p, owned[:v.n])
		return v.n, v.err
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	}
}
