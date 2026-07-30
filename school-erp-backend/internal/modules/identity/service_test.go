package identity

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/school-erp/backend/pkg/password"
)

func TestGeneratePasswordIsUsable(t *testing.T) {
	pw, err := GeneratePassword()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if len(pw) != passwordLength {
		t.Fatalf("length = %d, want %d", len(pw), passwordLength)
	}
	// The login endpoint enforces min=8. A generated password that cannot be used
	// to sign in would be an account nobody can reach.
	if len(pw) < 8 {
		t.Fatalf("generated password is shorter than the login minimum")
	}
	// It must survive the same hash/verify path a real password takes.
	hash, err := password.Hash(pw)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := password.Verify(pw, hash); err != nil {
		t.Fatalf("generated password does not verify against its own hash: %v", err)
	}
}

// The alphabet deliberately omits characters that get misread when a parent
// copies the password off an SMS or hears it read out over the phone.
func TestGeneratePasswordAvoidsAmbiguousCharacters(t *testing.T) {
	const ambiguous = "0O1lI5S8B"

	// Enough samples that a missed character would almost certainly show up.
	for i := 0; i < 200; i++ {
		pw, err := GeneratePassword()
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if strings.ContainsAny(pw, ambiguous) {
			t.Fatalf("password %q contains an ambiguous character from %q", pw, ambiguous)
		}
	}
}

func TestGeneratePasswordIsNotConstant(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		pw, err := GeneratePassword()
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if _, dup := seen[pw]; dup {
			t.Fatalf("generated the same password twice: %q", pw)
		}
		seen[pw] = struct{}{}
	}
}

func TestSubjectIdentifierPrefersPhone(t *testing.T) {
	// Indian parents overwhelmingly have a phone and often no email, and the
	// welcome message goes to the phone. Preferring email would create accounts
	// whose identifier the school cannot actually reach.
	s := Subject{Phone: "+919812345678", Email: "parent@example.com"}
	if got := s.Identifier(); got != "+919812345678" {
		t.Fatalf("Identifier() = %q, want the phone", got)
	}
}

func TestSubjectIdentifierFallsBackToEmail(t *testing.T) {
	s := Subject{Email: "teacher@example.com"}
	if got := s.Identifier(); got != "teacher@example.com" {
		t.Fatalf("Identifier() = %q, want the email", got)
	}
}

// A person with neither is not an error — it is very common for guardians — and
// the caller turns the empty identifier into a 'skipped' row rather than trying
// to create an account nobody could sign in to.
func TestSubjectIdentifierEmptyWhenNoContact(t *testing.T) {
	s := Subject{ID: uuid.New(), FullName: "No Contact"}
	if got := s.Identifier(); got != "" {
		t.Fatalf("Identifier() = %q, want empty", got)
	}
}

func TestSubjectTableRejectsUnknownType(t *testing.T) {
	// subject_type is interpolated into SQL, so an unrecognised value must error
	// rather than fall through to a default table.
	if _, err := subjectTable("students; DROP TABLE students"); err == nil {
		t.Fatal("expected an error for an unknown subject type")
	}
	for _, ok := range []string{SubjectStudent, SubjectGuardian, SubjectStaff} {
		if _, err := subjectTable(ok); err != nil {
			t.Fatalf("subjectTable(%q) errored: %v", ok, err)
		}
	}
}
