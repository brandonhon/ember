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

func TestResolvePasskeyRequireUV(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()

	// Unset → fallback (either direction).
	if got := s.ResolvePasskeyRequireUV(ctx, true); !got {
		t.Error("unset with fallback=true should be true")
	}
	if got := s.ResolvePasskeyRequireUV(ctx, false); got {
		t.Error("unset with fallback=false should be false")
	}

	// Put round-trips and wins over the opposite fallback.
	if err := s.PutPasskeyRequireUV(ctx, true); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.GetAppSetting(ctx, keyPasskeyRequireUV); v != "1" {
		t.Errorf("Put(true) stored %q, want \"1\"", v)
	}
	if got := s.ResolvePasskeyRequireUV(ctx, false); !got {
		t.Error("explicit on should win over fallback=false")
	}
	if err := s.PutPasskeyRequireUV(ctx, false); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.GetAppSetting(ctx, keyPasskeyRequireUV); v != "0" {
		t.Errorf("Put(false) stored %q, want \"0\"", v)
	}
	if got := s.ResolvePasskeyRequireUV(ctx, true); got {
		t.Error("explicit off should win over fallback=true")
	}

	// Every accepted spelling, case-insensitive; anything else → fallback.
	cases := []struct {
		row      string
		fallback bool
		want     bool
	}{
		{"true", false, true}, {"YES", false, true}, {"On", false, true}, {"1", false, true},
		{"false", true, false}, {"No", true, false}, {"OFF", true, false}, {"0", true, false},
		{"maybe", true, true}, {"maybe", false, false}, {"2", true, true},
	}
	for _, c := range cases {
		if err := s.PutAppSetting(ctx, keyPasskeyRequireUV, c.row); err != nil {
			t.Fatal(err)
		}
		if got := s.ResolvePasskeyRequireUV(ctx, c.fallback); got != c.want {
			t.Errorf("row %q fallback %v: got %v, want %v", c.row, c.fallback, got, c.want)
		}
	}
}

func TestResolveSummaryGraceSeconds(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()

	// No row: the fallback wins, itself clamped to [floor, ceil].
	if got := s.ResolveSummaryGraceSeconds(ctx, 45); got != 45 {
		t.Errorf("fallback: got %d, want 45", got)
	}
	if got := s.ResolveSummaryGraceSeconds(ctx, -5); got != SummaryGraceSecondsFloor {
		t.Errorf("fallback below floor: got %d, want %d", got, SummaryGraceSecondsFloor)
	}
	if got := s.ResolveSummaryGraceSeconds(ctx, 99999); got != SummaryGraceSecondsCeil {
		t.Errorf("fallback above ceil: got %d, want %d", got, SummaryGraceSecondsCeil)
	}

	// A stored 0 is a real value (disables the wait), unlike the >0 settings.
	if err := s.PutSummaryGraceSeconds(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSummaryGraceSeconds(ctx, 120); got != 0 {
		t.Errorf("stored 0: got %d, want 0", got)
	}
	if err := s.PutSummaryGraceSeconds(ctx, 300); err != nil {
		t.Fatal(err)
	}
	if got := s.ResolveSummaryGraceSeconds(ctx, 120); got != 300 {
		t.Errorf("stored 300: got %d, want 300", got)
	}

	// Put clamps rather than rejects.
	if err := s.PutSummaryGraceSeconds(ctx, 99999); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.GetAppSetting(ctx, keySummaryGraceSeconds); v != "3600" {
		t.Errorf("Put(99999) stored %q, want \"3600\"", v)
	}
	if err := s.PutSummaryGraceSeconds(ctx, -5); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.GetAppSetting(ctx, keySummaryGraceSeconds); v != "0" {
		t.Errorf("Put(-5) stored %q, want \"0\"", v)
	}

	// Raw rows: out-of-range stored values clamp; negative or unparseable
	// rows fall back (clamped fallback).
	for _, c := range []struct {
		row      string
		fallback int
		want     int
	}{
		{"99999", 120, SummaryGraceSecondsCeil},
		{"-1", 120, 120},
		{"-1", 99999, SummaryGraceSecondsCeil},
		{"abc", 77, 77},
	} {
		if err := s.PutAppSetting(ctx, keySummaryGraceSeconds, c.row); err != nil {
			t.Fatal(err)
		}
		if got := s.ResolveSummaryGraceSeconds(ctx, c.fallback); got != c.want {
			t.Errorf("row %q fallback %d: got %d, want %d", c.row, c.fallback, got, c.want)
		}
	}
}
