package worker

import (
	"errors"
	"math/rand/v2"
	"time"
)

// MaxRetryDelay caps the backoff: past this, waiting longer stops helping and
// only delays the job.
const MaxRetryDelay = time.Hour

// Backoff is the wait before the next attempt, after `attempt` attempts failed.
//
// Exponential: base, 2x, 4x, 8x... so a struggling service gets more room the
// longer it struggles. Then "equal jitter": half of that is fixed and half is
// random. Without jitter, every job that failed in the same second retries in
// the same second, and the herd knocks the service down again
// (TestThunderingHerd shows it). With full jitter, rand(0, exp), some retries
// would come back almost instantly; keeping half fixed avoids that.
//
// rnd returns a number in [0, 1); tests pass a fixed one.
func Backoff(base time.Duration, attempt int, rnd func() float64) time.Duration {
	if base <= 0 || attempt < 1 {
		return 0
	}
	exp := MaxRetryDelay
	// base << n overflows quickly; past 2^20 times the base we are at the cap anyway.
	if n := attempt - 1; n < 20 && base<<n < MaxRetryDelay {
		exp = base << n
	}
	half := exp / 2
	return half + time.Duration(rnd()*float64(exp-half))
}

// Permanent marks an error as not worth retrying: the job fails for good on
// the first attempt. Errors are retryable unless they say otherwise.
func Permanent(err error) error { return permanentError{err} }

type permanentError struct{ error }

func (e permanentError) Unwrap() error   { return e.error }
func (e permanentError) Retryable() bool { return false }

// retryable asks the error itself (any error in the chain with a Retryable
// method, like dispatch.HTTPError). The default is yes: a failure we know
// nothing about is more often a hiccup than a bug.
func retryable(err error) bool {
	var r interface{ Retryable() bool }
	if errors.As(err, &r) {
		return r.Retryable()
	}
	return true
}

// retryDelay picks the wait: what the app asked for (Retry-After) when it said
// so, otherwise the backoff.
func retryDelay(err error, base time.Duration, attempt int) time.Duration {
	var ra interface{ RetryAfter() time.Duration }
	if errors.As(err, &ra) {
		if d := ra.RetryAfter(); d > 0 {
			return min(d, MaxRetryDelay)
		}
	}
	return Backoff(base, attempt, rand.Float64)
}
