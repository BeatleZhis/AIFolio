package password

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	const secret = "correct horse battery staple"
	h, err := Hash(secret)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h, secret) || strings.Contains(h, "horse") {
		t.Fatalf("the stored form leaks the password: %q", h)
	}
	if !Verify(h, secret) {
		t.Fatal("the right password is refused")
	}
	if Verify(h, "correct horse battery stapl") {
		t.Fatal("a wrong password passes")
	}
	// The salt is random: two accounts with one password share nothing.
	again, _ := Hash(secret)
	if again == h {
		t.Fatal("two hashes of one password are equal: the salt is not random")
	}
	for _, bad := range []string{"", "pbkdf2-sha256", "md5$1$a$b", "pbkdf2-sha256$0$a$b", "pbkdf2-sha256$600000$$", "pbkdf2-sha256$600000$%!$%!"} {
		if Verify(bad, secret) {
			t.Fatalf("a malformed stored form passes: %q", bad)
		}
	}
}

func TestValidBoundsAPassword(t *testing.T) {
	for _, bad := range []string{"", "short", strings.Repeat("p", MaxLen+1)} {
		if Valid(bad) {
			t.Fatalf("%d characters accepted", len(bad))
		}
	}
	for _, good := range []string{strings.Repeat("p", MinLen), strings.Repeat("p", MaxLen)} {
		if !Valid(good) {
			t.Fatalf("%d characters refused", len(good))
		}
	}
}
