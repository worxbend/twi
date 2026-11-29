// Package twitchtest holds twitch test doubles. Production code must not
// import it.
package twitchtest

import (
	"context"
	"errors"
	"sync"

	"github.com/worxbend/twi/internal/auth"
)

// ErrFakeTokenValidatorNoResult is returned when a fake has no queued or
// default outcome for a validation request.
var ErrFakeTokenValidatorNoResult = errors.New("fake token validator has no result")

// FakeTokenValidationOutcome is one queued fake validation response.
type FakeTokenValidationOutcome struct {
	Result auth.TokenValidationResult
	Err    error
}

// FakeTokenValidator is an in-memory TokenValidator for app and CLI tests.
type FakeTokenValidator struct {
	mu sync.Mutex

	requests []auth.TokenCredentials
	outcomes []FakeTokenValidationOutcome
	def      FakeTokenValidationOutcome
	hasDef   bool
}

var _ auth.TokenValidator = (*FakeTokenValidator)(nil)

// NewFakeTokenValidator creates a fake validator with optional queued outcomes.
func NewFakeTokenValidator(outcomes ...FakeTokenValidationOutcome) *FakeTokenValidator {
	validator := &FakeTokenValidator{}
	validator.outcomes = append(validator.outcomes, outcomes...)
	return validator
}

// ValidateToken records credentials and returns the next queued or default
// outcome. It returns ctx.Err before recording when the context is canceled.
func (v *FakeTokenValidator) ValidateToken(ctx context.Context, credentials auth.TokenCredentials) (auth.TokenValidationResult, error) {
	if err := ctx.Err(); err != nil {
		return auth.TokenValidationResult{}, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	v.requests = append(v.requests, credentials)
	if len(v.outcomes) > 0 {
		next := v.outcomes[0]
		v.outcomes = v.outcomes[1:]
		return next.Result, next.Err
	}
	if v.hasDef {
		return v.def.Result, v.def.Err
	}
	return auth.TokenValidationResult{}, ErrFakeTokenValidatorNoResult
}

// Queue appends an outcome returned by a future ValidateToken call.
func (v *FakeTokenValidator) Queue(result auth.TokenValidationResult, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.outcomes = append(v.outcomes, FakeTokenValidationOutcome{Result: result, Err: err})
}

// SetDefault sets the outcome returned after all queued outcomes are consumed.
func (v *FakeTokenValidator) SetDefault(result auth.TokenValidationResult, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.def = FakeTokenValidationOutcome{Result: result, Err: err}
	v.hasDef = true
}

// Requests returns a copy of credential requests recorded by the fake. The
// returned values may contain secrets and should only be used in tests.
func (v *FakeTokenValidator) Requests() []auth.TokenCredentials {
	v.mu.Lock()
	defer v.mu.Unlock()

	requests := make([]auth.TokenCredentials, len(v.requests))
	copy(requests, v.requests)
	return requests
}
