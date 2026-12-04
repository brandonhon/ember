package config

import (
	"strings"
	"testing"
)

// Load is LoadFromMap over the real process environment. Every variable the
// assertions depend on is pinned with t.Setenv so an operator's shell can't
// leak in; Load reads no files.
func TestLoad_ReadsProcessEnvironment(t *testing.T) {
	t.Setenv("EMBER_SESSION_KEY", strings.Repeat("e", 32))
	t.Setenv("EMBER_ADDR", ":7070")
	t.Setenv("EMBER_TEST_MODE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":7070" {
		t.Errorf("Addr = %q, want :7070 from the environment", cfg.Addr)
	}

	t.Setenv("EMBER_ADDR", "")
	t.Setenv("EMBER_SESSION_KEY", "short")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "EMBER_SESSION_KEY") {
		t.Errorf("short key from env: err=%v, want one naming EMBER_SESSION_KEY", err)
	}
}
