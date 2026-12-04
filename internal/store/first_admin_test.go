package store

import (
	"context"
	"testing"

	"github.com/brandonhon/ember/internal/models"
)

func TestFirstAdminID(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()

	if id, err := s.FirstAdminID(ctx); err != nil || id != 0 {
		t.Fatalf("no users: id=%d err=%v, want 0,nil", id, err)
	}
	_, _ = s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	if id, err := s.FirstAdminID(ctx); err != nil || id != 0 {
		t.Fatalf("no admins: id=%d err=%v, want 0,nil", id, err)
	}
	first, _ := s.CreateUser(ctx, models.User{Username: "root", PasswordHash: "h", IsAdmin: true})
	_, _ = s.CreateUser(ctx, models.User{Username: "root2", PasswordHash: "h", IsAdmin: true})
	if id, err := s.FirstAdminID(ctx); err != nil || id != first.ID {
		t.Fatalf("FirstAdminID = %d err=%v, want lowest admin id %d", id, err, first.ID)
	}
}
