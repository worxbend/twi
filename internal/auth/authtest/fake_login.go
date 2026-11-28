// Package authtest holds auth test doubles. Production code must not import
// it.
package authtest

import (
	"context"
	"errors"
	"sync"

	"github.com/worxbend/twi/internal/auth"
)

// ErrFakeLoginFlowNoResult is returned when a fake login flow has no queued or
// default outcome for a request.
var ErrFakeLoginFlowNoResult = errors.New("fake login flow has no result")

// FakeLoginChallengeOutcome is one queued BeginLogin response.
type FakeLoginChallengeOutcome struct {
	Challenge auth.LoginChallenge
	Err       error
}

// FakeLoginResultOutcome is one queued CompleteLogin response.
type FakeLoginResultOutcome struct {
	Result auth.LoginResult
	Err    error
}

// FakeLoginFlow is an in-memory LoginFlow for unit tests. Recorded requests may
// contain secrets and should not be printed outside tests.
type FakeLoginFlow struct {
	mu sync.Mutex

	beginRequests   []auth.LoginRequest
	completeCalls   []auth.LoginCallback
	beginOutcomes   []FakeLoginChallengeOutcome
	completeResults []FakeLoginResultOutcome
	defaultBegin    FakeLoginChallengeOutcome
	defaultComplete FakeLoginResultOutcome
	hasDefaultBegin bool
	hasDefaultDone  bool
}

var _ auth.LoginFlow = (*FakeLoginFlow)(nil)

// NewFakeLoginFlow creates an empty fake login flow.
func NewFakeLoginFlow() *FakeLoginFlow {
	return &FakeLoginFlow{}
}

// BeginLogin records request and returns the next queued or default challenge.
// It returns ctx.Err before recording when the context is canceled.
func (f *FakeLoginFlow) BeginLogin(ctx context.Context, request auth.LoginRequest) (auth.LoginChallenge, error) {
	if err := ctx.Err(); err != nil {
		return auth.LoginChallenge{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.beginRequests = append(f.beginRequests, cloneLoginRequest(request))
	if len(f.beginOutcomes) > 0 {
		next := f.beginOutcomes[0]
		f.beginOutcomes = f.beginOutcomes[1:]
		return cloneLoginChallenge(next.Challenge), next.Err
	}
	if f.hasDefaultBegin {
		return cloneLoginChallenge(f.defaultBegin.Challenge), f.defaultBegin.Err
	}
	return auth.LoginChallenge{}, ErrFakeLoginFlowNoResult
}

// CompleteLogin records callback and returns the next queued or default result.
// It returns ctx.Err before recording when the context is canceled.
func (f *FakeLoginFlow) CompleteLogin(ctx context.Context, callback auth.LoginCallback) (auth.LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return auth.LoginResult{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.completeCalls = append(f.completeCalls, callback)
	if len(f.completeResults) > 0 {
		next := f.completeResults[0]
		f.completeResults = f.completeResults[1:]
		return cloneLoginResult(next.Result), next.Err
	}
	if f.hasDefaultDone {
		return cloneLoginResult(f.defaultComplete.Result), f.defaultComplete.Err
	}
	return auth.LoginResult{}, ErrFakeLoginFlowNoResult
}

// QueueBegin appends a BeginLogin outcome returned by a future call.
func (f *FakeLoginFlow) QueueBegin(challenge auth.LoginChallenge, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.beginOutcomes = append(f.beginOutcomes, FakeLoginChallengeOutcome{Challenge: cloneLoginChallenge(challenge), Err: err})
}

// QueueComplete appends a CompleteLogin outcome returned by a future call.
func (f *FakeLoginFlow) QueueComplete(result auth.LoginResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.completeResults = append(f.completeResults, FakeLoginResultOutcome{Result: cloneLoginResult(result), Err: err})
}

// SetDefaultBegin sets the BeginLogin outcome returned after queued outcomes
// are consumed.
func (f *FakeLoginFlow) SetDefaultBegin(challenge auth.LoginChallenge, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.defaultBegin = FakeLoginChallengeOutcome{Challenge: cloneLoginChallenge(challenge), Err: err}
	f.hasDefaultBegin = true
}

// SetDefaultComplete sets the CompleteLogin outcome returned after queued
// outcomes are consumed.
func (f *FakeLoginFlow) SetDefaultComplete(result auth.LoginResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.defaultComplete = FakeLoginResultOutcome{Result: cloneLoginResult(result), Err: err}
	f.hasDefaultDone = true
}

// BeginRequests returns a copy of BeginLogin requests recorded by the fake.
// The returned values may contain secrets and should only be used in tests.
func (f *FakeLoginFlow) BeginRequests() []auth.LoginRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	requests := make([]auth.LoginRequest, len(f.beginRequests))
	for i := range f.beginRequests {
		requests[i] = cloneLoginRequest(f.beginRequests[i])
	}
	return requests
}

// CompleteCalls returns a copy of CompleteLogin callbacks recorded by the fake.
// The returned values may contain secrets and should only be used in tests.
func (f *FakeLoginFlow) CompleteCalls() []auth.LoginCallback {
	f.mu.Lock()
	defer f.mu.Unlock()

	calls := make([]auth.LoginCallback, len(f.completeCalls))
	copy(calls, f.completeCalls)
	return calls
}

func cloneLoginRequest(request auth.LoginRequest) auth.LoginRequest {
	request.Scopes = cloneScopes(request.Scopes)
	return request
}

func cloneLoginChallenge(challenge auth.LoginChallenge) auth.LoginChallenge {
	challenge.Scopes = cloneScopes(challenge.Scopes)
	return challenge
}

func cloneLoginResult(result auth.LoginResult) auth.LoginResult {
	result.Scopes = cloneScopes(result.Scopes)
	result.Tokens = cloneTokenSet(result.Tokens)
	return result
}

func cloneTokenSet(tokens auth.TokenSet) auth.TokenSet {
	tokens.Scopes = cloneScopes(tokens.Scopes)
	return tokens
}

// cloneScopes mirrors auth's unexported helper, so the fake never shares a
// caller's backing array.
func cloneScopes(scopes []auth.Scope) []auth.Scope {
	if scopes == nil {
		return nil
	}
	return append([]auth.Scope(nil), scopes...)
}
