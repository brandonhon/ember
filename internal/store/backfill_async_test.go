package store

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
)

// msgHandler forwards each log record's message so a test can wait on the
// background goroutine without sleeping.
type msgHandler struct{ ch chan string }

func (h msgHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h msgHandler) Handle(_ context.Context, r slog.Record) error {
	h.ch <- r.Message
	return nil
}
func (h msgHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h msgHandler) WithGroup(string) slog.Handler      { return h }

func waitLog(t *testing.T, ch chan string) string {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("backfill goroutine never logged")
		return ""
	}
}

func TestBackfillClustersAsync(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	f, _ := s.UpsertFeed(ctx, models.Feed{URL: "https://x.test/feed", Title: "X"})
	a, _, err := s.UpsertArticle(ctx, mkArticle(f.ID, "g", "Central bank raises rates", "h", 1000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE articles SET cluster_id = '', title_fingerprint = '' WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}

	ch := make(chan string, 4)
	s.BackfillClustersAsync(ctx, slog.New(msgHandler{ch}))
	if m := waitLog(t, ch); m != "backfill clusters complete" {
		t.Fatalf("log = %q, want completion", m)
	}
	var cid, fp string
	_ = s.DB.QueryRowContext(ctx, `SELECT cluster_id, title_fingerprint FROM articles WHERE id = ?`, a.ID).Scan(&cid, &fp)
	if cid == "" || fp == "" {
		t.Errorf("after async backfill cluster_id=%q fingerprint=%q, want both set", cid, fp)
	}

	// A cancelled context is reported as cancelled, not as a failure.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	s.BackfillClustersAsync(cctx, slog.New(msgHandler{ch}))
	if m := waitLog(t, ch); m != "backfill clusters cancelled" {
		t.Errorf("log = %q, want cancelled", m)
	}
}
