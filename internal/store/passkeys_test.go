package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brandonhon/ember/internal/models"
)

func insertTestPasskey(t *testing.T, s *Store, userID int64, cred, name string) models.Passkey {
	t.Helper()
	p, err := s.InsertPasskey(context.Background(), models.Passkey{
		UserID: userID, CredentialID: []byte(cred), PublicKey: []byte("pk"), AAGUID: []byte{}, Name: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAnyPasskeyExists(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})

	if ok, err := s.AnyPasskeyExists(ctx); err != nil || ok {
		t.Fatalf("empty table: ok=%v err=%v, want false", ok, err)
	}
	insertTestPasskey(t, s, alice.ID, "c1", "laptop")
	if ok, err := s.AnyPasskeyExists(ctx); err != nil || !ok {
		t.Fatalf("after insert: ok=%v err=%v, want true", ok, err)
	}
}

// RenamePasskey and DeletePasskey are scoped by user_id so a guessed id from
// another account is indistinguishable from a missing one.
func TestRenameAndDeletePasskey_OwnershipScoped(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, models.User{Username: "alice", PasswordHash: "h"})
	bob, _ := s.CreateUser(ctx, models.User{Username: "bob", PasswordHash: "h"})
	pk := insertTestPasskey(t, s, alice.ID, "c1", "laptop")

	if err := s.RenamePasskey(ctx, bob.ID, pk.ID, "pwned"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob rename alice's passkey: err=%v, want ErrNotFound", err)
	}
	if err := s.DeletePasskey(ctx, bob.ID, pk.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob delete alice's passkey: err=%v, want ErrNotFound", err)
	}
	list, _ := s.ListPasskeys(ctx, alice.ID)
	if len(list) != 1 || list[0].Name != "laptop" {
		t.Fatalf("alice's passkeys after bob's attempts: %+v, want one named laptop", list)
	}

	if err := s.RenamePasskey(ctx, alice.ID, pk.ID, "desktop"); err != nil {
		t.Fatalf("owner rename: %v", err)
	}
	list, _ = s.ListPasskeys(ctx, alice.ID)
	if len(list) != 1 || list[0].Name != "desktop" {
		t.Fatalf("after rename: %+v, want name desktop", list)
	}

	if err := s.DeletePasskey(ctx, alice.ID, pk.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if list, _ = s.ListPasskeys(ctx, alice.ID); len(list) != 0 {
		t.Fatalf("after delete: %+v, want none", list)
	}
	if err := s.DeletePasskey(ctx, alice.ID, pk.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: err=%v, want ErrNotFound", err)
	}
	if err := s.RenamePasskey(ctx, alice.ID, pk.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rename deleted passkey: err=%v, want ErrNotFound", err)
	}
}

func TestCleanupWebAuthnSessions_RemovesOnlyExpired(t *testing.T) {
	s := NewTest(t)
	ctx := context.Background()
	now := time.Unix(1700000000, 0)
	s.Now = func() time.Time { return now }

	for _, sess := range []WebAuthnSession{
		{ID: "stale", Data: []byte("{}"), Purpose: "login", CreatedAt: now.Add(-6 * time.Minute).Unix()},
		{ID: "live", Data: []byte("{}"), Purpose: "login", CreatedAt: now.Add(-1 * time.Minute).Unix()},
	} {
		if err := s.PutWebAuthnSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CleanupWebAuthnSessions(ctx); err != nil {
		t.Fatal(err)
	}

	var ids []string
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM webauthn_sessions ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	if len(ids) != 1 || ids[0] != "live" {
		t.Fatalf("sessions after cleanup = %v, want [live]", ids)
	}
}
