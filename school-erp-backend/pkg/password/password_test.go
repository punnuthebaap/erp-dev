package password

import "testing"

func TestHashVerifyRoundTrip(t *testing.T) {
	h, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := Verify("correct horse battery staple", h); err != nil {
		t.Fatalf("verify should succeed: %v", err)
	}
	if err := Verify("wrong password", h); err != ErrMismatch {
		t.Fatalf("want ErrMismatch, got %v", err)
	}
}

func TestHashIsSalted(t *testing.T) {
	a, _ := Hash("same")
	b, _ := Hash("same")
	if a == b {
		t.Fatal("identical passwords produced identical hashes — salt is not random")
	}
}

func TestVerifyRejectsMalformed(t *testing.T) {
	for _, bad := range []string{"", "plaintext", "$argon2id$broken", "$bcrypt$v=19$m=1,t=1,p=1$a$b"} {
		if err := Verify("x", bad); err != ErrMismatch {
			t.Fatalf("malformed hash %q should yield ErrMismatch, got %v", bad, err)
		}
	}
}
