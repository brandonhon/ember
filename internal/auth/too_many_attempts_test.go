package auth

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// The throttle error reads exactly like the sentinel (so a handler logging it
// doesn't leak the wait), matches it via errors.Is even when wrapped, and
// still yields the wait via AsTooManyAttempts.
func TestTooManyAttemptsError(t *testing.T) {
	err := fmt.Errorf("login: %w", &TooManyAttemptsError{RetryAfter: 30 * time.Second})

	var tm *TooManyAttemptsError
	if !errors.As(err, &tm) || tm.Error() != ErrTooManyAttempts.Error() {
		t.Errorf("Error() = %q, want %q", tm.Error(), ErrTooManyAttempts.Error())
	}
	if !errors.Is(err, ErrTooManyAttempts) {
		t.Error("errors.Is(wrapped, ErrTooManyAttempts) = false")
	}
	if d, ok := AsTooManyAttempts(err); !ok || d != 30*time.Second {
		t.Errorf("AsTooManyAttempts = %v,%v, want 30s,true", d, ok)
	}
	if _, ok := AsTooManyAttempts(errors.New("other")); ok {
		t.Error("AsTooManyAttempts matched an unrelated error")
	}
}
