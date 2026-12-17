package helix

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// RetryPolicy defaults to two retries, each only when its wait is at most two
// minutes, and never allows more than five retries.
const (
	defaultMaxRetries    = 2
	maxRetriesCap        = 5
	defaultMaxRetryDelay = 2 * time.Minute
	// maxRetryAfter bounds a delta-seconds Retry-After header; a larger value
	// is ignored rather than trusted.
	maxRetryAfter = 24 * time.Hour
)

// HTTPError retains safe server status and quota information through error wrapping.
// Ambiguous means a write may have reached Twitch without a reliable acceptance response.
type HTTPError struct {
	Operation          string
	Endpoint           string
	StatusCode         int
	Detail             string
	RetryAfter         time.Duration
	RateLimitReset     time.Time
	RateLimitRemaining int
	RateLimitLimit     int
	Ambiguous          bool
}

func (e *HTTPError) Error() string {
	if e.StatusCode == 0 {
		return e.Operation + ": " + e.Detail
	}
	detail := ""
	if e.Detail != "" {
		detail = ": " + e.Detail
	}
	return fmt.Sprintf("%s: twitch %s returned HTTP %d%s", e.Operation, e.Endpoint, e.StatusCode, detail)
}
func (e *HTTPError) RetryableRead() bool {
	switch e.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}
func (e *HTTPError) RetryableSend() bool {
	return e.StatusCode == http.StatusTooManyRequests && !e.Ambiguous
}

// RetryPolicy only permits retries when the response explicitly rejected the request.
// Unknown write outcomes never enter this policy. WaitFunc and Now make pacing testable.
type RetryPolicy struct {
	MaxRetries int
	Wait       bool
	MaxDelay   time.Duration
	Now        func() time.Time
	WaitFunc   func(context.Context, time.Duration) error
}

func normalizeRetryPolicy(p *RetryPolicy) RetryPolicy {
	value := RetryPolicy{MaxRetries: defaultMaxRetries, Wait: true, MaxDelay: defaultMaxRetryDelay, Now: time.Now, WaitFunc: waitForRetry}
	if p != nil {
		value = *p
		if value.Now == nil {
			value.Now = time.Now
		}
		if value.WaitFunc == nil {
			value.WaitFunc = waitForRetry
		}
		if value.MaxDelay <= 0 {
			value.MaxDelay = defaultMaxRetryDelay
		}
	}
	value.MaxRetries = min(max(value.MaxRetries, 0), maxRetriesCap)
	return value
}

func (p RetryPolicy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// next reports how long to wait before retrying after failure, or false when
// the caller should return failure now: it is not retryable, waiting is off,
// attempts are spent, the delay exceeds MaxDelay, or the wait would outlast
// ctx's deadline. Sleeping into a deadline only to report a bare context error
// hides the rate limit that caused it.
func (p RetryPolicy) next(ctx context.Context, failure *HTTPError, attempt int, retryable func(*HTTPError) bool) (time.Duration, bool) {
	if !retryable(failure) || !p.Wait || attempt >= p.MaxRetries {
		return 0, false
	}
	delay := rateDelay(failure, p.now())
	if delay > p.MaxDelay {
		return 0, false
	}
	// Deadlines are on the real clock, which p.Now may be faking.
	if deadline, ok := ctx.Deadline(); ok && delay > time.Until(deadline) {
		return 0, false
	}
	return delay, true
}

// waitFailure keeps the HTTP failure that prompted a retry reachable when the
// wait before that retry fails, so callers still see the rate limit.
func waitFailure(failure, waitErr error) error {
	return fmt.Errorf("%w: wait for Twitch rate limit: %w", failure, waitErr)
}
func waitForRetry(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func rateDelay(e *HTTPError, now time.Time) time.Duration {
	delay := max(e.RetryAfter, e.RateLimitReset.Sub(now))
	if delay <= 0 {
		delay = time.Second
	}
	return delay
}
func quotaHeaders(header http.Header, now time.Time) (time.Duration, time.Time, int, int) {
	var delay time.Duration
	var reset time.Time
	if raw := header.Get("Retry-After"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 && n <= int64(maxRetryAfter/time.Second) {
			delay = time.Duration(n) * time.Second
		} else if at, err := http.ParseTime(raw); err == nil && at.After(now) {
			delay = at.Sub(now)
		}
	}
	if n, err := strconv.ParseInt(header.Get("Ratelimit-Reset"), 10, 64); err == nil && n > 0 {
		reset = time.Unix(n, 0).UTC()
	}
	readCount := func(name string) int {
		n, err := strconv.Atoi(header.Get(name))
		if err != nil || n < 0 {
			return -1
		}
		return n
	}
	return delay, reset, readCount("Ratelimit-Remaining"), readCount("Ratelimit-Limit")
}
func (t transport) httpError(resp *http.Response, labels errorLabels) *HTTPError {
	detail, readErr := readSmallBody(resp.Body)
	if readErr != nil {
		detail = "could not read bounded error response"
	}
	// Both the request's token and the current live token are private: rotation may
	// have happened while this request was in flight.
	detail = secret.NewRedactor(requestAuthSecrets(t.token(), resp.Request)...).RedactDisplay(detail)
	delay, reset, remaining, limit := quotaHeaders(resp.Header, t.retry.now())
	ambiguous := resp.StatusCode >= http.StatusInternalServerError && resp.Request != nil && resp.Request.Method != http.MethodGet && resp.Request.Method != http.MethodHead
	return &HTTPError{Operation: labels.action, Endpoint: labels.endpoint, StatusCode: resp.StatusCode, Detail: detail, RetryAfter: delay, RateLimitReset: reset, RateLimitRemaining: remaining, RateLimitLimit: limit, Ambiguous: ambiguous}
}
