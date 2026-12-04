package store

import (
	"context"
	"testing"
	"time"
)

func TestResolvePollMinInterval(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	fb := 30 * time.Minute

	// Unset → fallback.
	if got := s.ResolvePollMinInterval(ctx, fb); got != fb {
		t.Errorf("unset: got %v, want fallback %v", got, fb)
	}

	// Round-trips a valid value.
	if err := s.PutPollMinInterval(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolvePollMinInterval(ctx, fb); got != time.Hour {
		t.Errorf("after put 1h: got %v, want 1h", got)
	}

	// Put clamps out-of-range values to the hard bounds.
	if err := s.PutPollMinInterval(ctx, time.Minute); err != nil { // below floor
		t.Fatal(err)
	}
	if got := s.ResolvePollMinInterval(ctx, fb); got != PollMinIntervalFloor {
		t.Errorf("below floor: got %v, want %v", got, PollMinIntervalFloor)
	}
	if err := s.PutPollMinInterval(ctx, 48*time.Hour); err != nil { // above ceil
		t.Fatal(err)
	}
	if got := s.ResolvePollMinInterval(ctx, fb); got != PollMinIntervalCeil {
		t.Errorf("above ceil: got %v, want %v", got, PollMinIntervalCeil)
	}
}

func TestResolveSMTPSettings_FallbackWhenUnset(t *testing.T) {
	s := NewTest(t)
	fb := SMTPSettings{
		Host: "env.smtp.test", Port: 587, Username: "u",
		Password: "envpw", From: "ember@env", StartTLS: true,
	}
	got := s.ResolveSMTPSettings(context.Background(), fb)
	if got != fb {
		t.Errorf("with no app_settings rows, resolved config should equal fallback; got %+v want %+v", got, fb)
	}
}

func TestResolveSMTPSettings_OverridesFromStore(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	fb := SMTPSettings{Host: "env", Port: 587, From: "env@x", StartTLS: true}

	// Override host, port, and STARTTLS via the typed setter; leave the rest
	// alone — fallback should still fill them in.
	host := "db.smtp.test"
	port := 2525
	starttls := false
	if err := s.PutSMTPSettings(ctx, SMTPUpdate{Host: &host, Port: &port, StartTLS: &starttls}); err != nil {
		t.Fatal(err)
	}
	got := s.ResolveSMTPSettings(ctx, fb)
	if got.Host != host || got.Port != port || got.StartTLS != starttls {
		t.Errorf("override missed: got %+v", got)
	}
	if got.From != fb.From {
		t.Errorf("untouched field should fall back: got From=%q want %q", got.From, fb.From)
	}
}

func TestPutSMTPSettings_PasswordRules(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	pw := "secret123"
	if err := s.PutSMTPSettings(ctx, SMTPUpdate{Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSMTPSettings(ctx, SMTPSettings{}); got.Password != pw {
		t.Errorf("password not stored: got %q want %q", got.Password, pw)
	}
	// Empty-pointer password does NOT clear the stored value — that requires
	// the explicit clear flag.
	empty := ""
	if err := s.PutSMTPSettings(ctx, SMTPUpdate{Password: &empty}); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSMTPSettings(ctx, SMTPSettings{}); got.Password != pw {
		t.Errorf("empty password should be a no-op; got %q want %q", got.Password, pw)
	}
	// ClearPassword: true does the actual clear.
	if err := s.PutSMTPSettings(ctx, SMTPUpdate{ClearPassword: true}); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSMTPSettings(ctx, SMTPSettings{}); got.Password != "" {
		t.Errorf("clear flag should clear; got %q", got.Password)
	}
}

func TestResolveBacklogHours_DefaultsAndOverride(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	if got := s.ResolveBacklogHours(ctx, 48); got != 48 {
		t.Errorf("unset → fallback; got %d want 48", got)
	}
	if err := s.PutBacklogHours(ctx, 24); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveBacklogHours(ctx, 48); got != 24 {
		t.Errorf("override; got %d want 24", got)
	}
	if err := s.PutBacklogHours(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveBacklogHours(ctx, 48); got != 0 {
		t.Errorf("zero is a valid 'no gate' override; got %d want 0", got)
	}
	if err := s.PutBacklogHours(ctx, -5); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveBacklogHours(ctx, 48); got != 0 {
		t.Errorf("negative gets coerced to zero; got %d want 0", got)
	}
}

// The poller computes time.Duration(hours)*time.Hour, which overflows into a
// negative duration (a future cutoff that drops every entry) for huge values.
// Anything past RetentionHours is clamped there: the poller skips older
// entries regardless, so it is the largest meaningful window.
func TestResolveBacklogHours_ClampsToRetention(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	if err := s.PutBacklogHours(ctx, 1<<50); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveBacklogHours(ctx, 48); got != RetentionHours {
		t.Errorf("huge stored value: got %d want %d", got, RetentionHours)
	}
	// A row written before the clamp existed, or by hand.
	if err := s.PutAppSetting(ctx, keyInitialBacklogHours, "9223372036854775807"); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveBacklogHours(ctx, 48); got != RetentionHours {
		t.Errorf("huge legacy row: got %d want %d", got, RetentionHours)
	}
	// The env-derived fallback goes through the same clamp.
	s2 := NewTest(t)
	if got := s2.ResolveBacklogHours(ctx, 1<<50); got != RetentionHours {
		t.Errorf("huge fallback: got %d want %d", got, RetentionHours)
	}
}

func TestResolveUpdateCheckEnabled(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()

	// Unset → fallback (either direction).
	if got := s.ResolveUpdateCheckEnabled(ctx, true); !got {
		t.Error("unset with fallback=true should be true")
	}
	if got := s.ResolveUpdateCheckEnabled(ctx, false); got {
		t.Error("unset with fallback=false should be false")
	}

	// Explicit off overrides a true fallback.
	if err := s.PutUpdateCheckEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveUpdateCheckEnabled(ctx, true); got {
		t.Error("explicit off should win over fallback=true")
	}

	// Explicit on overrides a false fallback.
	if err := s.PutUpdateCheckEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveUpdateCheckEnabled(ctx, false); !got {
		t.Error("explicit on should win over fallback=false")
	}
}

func TestSummaryTimeoutSeconds_ResolveAndClamp(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()

	// No row: the env-derived fallback wins, itself clamped.
	if got := s.ResolveSummaryTimeoutSeconds(ctx, 45); got != 45 {
		t.Fatalf("fallback: got %d, want 45", got)
	}
	if got := s.ResolveSummaryTimeoutSeconds(ctx, 5); got != SummaryTimeoutSecondsFloor {
		t.Fatalf("fallback below floor: got %d, want %d", got, SummaryTimeoutSecondsFloor)
	}

	// A stored row wins over the fallback.
	if err := s.PutSummaryTimeoutSeconds(ctx, 300); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSummaryTimeoutSeconds(ctx, 45); got != 300 {
		t.Fatalf("stored: got %d, want 300", got)
	}

	// Out-of-range writes are clamped, not rejected.
	if err := s.PutSummaryTimeoutSeconds(ctx, 99999); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSummaryTimeoutSeconds(ctx, 45); got != SummaryTimeoutSecondsCeil {
		t.Fatalf("clamped: got %d, want %d", got, SummaryTimeoutSecondsCeil)
	}
}
