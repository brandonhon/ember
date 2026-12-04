package emailinbox

import (
	"net/smtp"
	"testing"
)

// The inbox is a receive-only MX: AUTH is neither advertised nor a gate. The
// session doesn't implement go-smtp's AuthSession, so AuthPlain is never
// reached over the wire; calling it directly accepts anything and grants
// nothing — an unknown recipient is still refused afterwards.
func TestSMTP_AuthIsNotAGate(t *testing.T) {
	addr, store := startServer(t, nil)

	c, err := smtp.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("client.test"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.Extension("AUTH"); ok {
		t.Error("server advertises AUTH; the inbox should not")
	}

	s := &session{s: &Server{cfg: Config{Domain: "mail.test"}, store: store}}
	if err := s.AuthPlain("anyone", "anything"); err != nil {
		t.Errorf("AuthPlain = %v, want nil", err)
	}
	if err := s.Rcpt("UNKNOWNHANDL@mail.test", nil); err == nil {
		t.Error("unknown recipient accepted after AuthPlain")
	}
	if len(s.rcpts) != 0 {
		t.Errorf("rcpts = %+v, want none", s.rcpts)
	}
}
