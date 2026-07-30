package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/pkg/password"
)

// Notifier is how a new login is delivered. It is an interface so this package
// does not depend on the notice module — the outbox is the implementation, but
// the backfill command deliberately passes a no-op one.
type Notifier interface {
	EnqueueOne(ctx context.Context, tx pgx.Tx, branchID uuid.UUID,
		studentID, userID *uuid.UUID, phone, kind, subject, body, dedupeKey string,
		channels []string) (bool, error)
}

// NopNotifier drops the message. Used by the backfill, where sending a few
// thousand parents an SMS in one burst is a decision a school makes on purpose,
// not a side effect of running a migration command.
type NopNotifier struct{}

func (NopNotifier) EnqueueOne(context.Context, pgx.Tx, uuid.UUID, *uuid.UUID, *uuid.UUID,
	string, string, string, string, string, []string) (bool, error) {
	return false, nil
}

// MaxAttempts bounds retries of a single request. Past this the row stops being
// claimed and shows up in the 'pending with attempts exhausted' list, which is a
// question for a human rather than something to keep hammering.
const MaxAttempts = 5

type Service struct {
	repo     *Repository
	control  *ControlRepository
	notifier Notifier
	log      *slog.Logger
	// SchoolName appears in the welcome message. A parent with children at two
	// schools now genuinely needs to know which one is texting them.
	schoolName string
}

func NewService(r *Repository, c *ControlRepository, n Notifier, log *slog.Logger) *Service {
	return &Service{repo: r, control: c, notifier: n, log: log}
}

// WithSchool returns a copy bound to one school's display name.
func (s *Service) WithSchool(name string) *Service {
	cp := *s
	cp.schoolName = name
	return &cp
}

// Run drains the provisioning queue for one school, inside one tenant
// transaction. It is the worker's entry point and is safe to run concurrently
// with itself — ClaimPending uses SKIP LOCKED.
func (s *Service) Run(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, batch int) (Outcome, error) {
	out := Outcome{StartedAt: time.Now()}

	pending, err := s.repo.ClaimPending(ctx, tx, batch, MaxAttempts)
	if err != nil {
		return out, err
	}
	out.Claimed = len(pending)

	for _, req := range pending {
		res, err := s.provision(ctx, tx, tenantID, req)
		if err != nil {
			// A failure here is transient by assumption — the row stays pending
			// and is retried. It must not abort the transaction, or one bad row
			// takes the whole batch with it.
			out.Failed++
			if rerr := s.repo.RecordError(ctx, tx, req.ID, err.Error()); rerr != nil {
				return out, rerr
			}
			s.log.Warn("login provisioning failed, will retry",
				"subject_type", req.SubjectType, "subject_id", req.SubjectID,
				"attempt", req.Attempts, "error", err)
			continue
		}

		switch res.Status {
		case StatusProvisioned:
			out.Provisioned++
		case StatusSkipped:
			out.Skipped++
		case StatusConflict:
			out.Conflicts++
		}
	}
	return out, nil
}

// provision handles exactly one request.
//
// The ordering is the interesting part. control.users is written first and the
// tenant-side link second, because the reverse would point a student row at a
// login that might never exist. If the link then fails, the just-created login
// is deleted — it has no other referent, so leaving it would be an unreachable
// account holding a phone number hostage against the unique index.
func (s *Service) provision(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, req Request) (Result, error) {
	res := Result{Request: req}

	subject, err := s.repo.LoadSubject(ctx, tx, req.SubjectType, req.SubjectID)
	if errors.Is(err, ErrNoRows) {
		// Admitted then deleted, or a staff member who left before the job ran.
		res.Status = StatusSkipped
		return res, s.repo.MarkTerminal(ctx, tx, req.ID, StatusSkipped, "subject no longer exists")
	}
	if err != nil {
		return res, err
	}

	// Already linked — a retry after a partial success, or an admin who created
	// the login by hand in between.
	existing, err := s.repo.CurrentUserID(ctx, tx, req.SubjectType, req.SubjectID)
	if err != nil {
		return res, err
	}
	if existing != nil {
		res.Status, res.UserID = StatusProvisioned, existing
		return res, s.repo.MarkProvisioned(ctx, tx, req.ID, *existing)
	}

	identifier := subject.Identifier()
	if identifier == "" {
		// Very common for guardians in practice, and not an error: the school
		// simply has no contact detail on file. It shows up in the skipped list,
		// which is a useful worklist for the office.
		res.Status = StatusSkipped
		return res, s.repo.MarkTerminal(ctx, tx, req.ID, StatusSkipped,
			"no phone or email on record")
	}

	// Somebody at this school already signs in with this identifier. It might be
	// this same person under a second record, or a shared family phone number,
	// or a data-entry mistake. All three need a human, and none of them should
	// silently hand one person access to another's account.
	if uid, role, err := s.control.FindUserByIdentifier(ctx, tenantID, identifier); err == nil {
		res.Status = StatusConflict
		return res, s.repo.MarkTerminal(ctx, tx, req.ID, StatusConflict,
			fmt.Sprintf("identifier %q is already the login of a %s (user %s)", identifier, role, uid))
	} else if !errors.Is(err, ErrNoRows) {
		return res, err
	}

	roleID, err := s.repo.RoleIDByKey(ctx, tx, subject.RoleKey)
	if err != nil {
		return res, fmt.Errorf("resolve role %q: %w", subject.RoleKey, err)
	}

	plain, err := GeneratePassword()
	if err != nil {
		return res, err
	}
	hash, err := password.Hash(plain)
	if err != nil {
		return res, err
	}

	userID, err := s.control.CreateUser(ctx, tenantID, subject.BranchID, roleID,
		subject.RoleKey, subject.FullName, subject.Email, subject.Phone, hash)
	if err != nil {
		return res, fmt.Errorf("create login: %w", err)
	}

	if err := s.repo.LinkUser(ctx, tx, req.SubjectType, req.SubjectID, userID); err != nil {
		// Undo the login rather than leave it orphaned. Best effort: if this
		// also fails, the row is retried and the next attempt will report a
		// conflict against the orphan, which is at least visible.
		if derr := s.control.DeleteUser(ctx, userID); derr != nil {
			s.log.Error("orphaned login: created but neither linked nor removed",
				"user_id", userID, "subject_type", req.SubjectType, "subject_id", req.SubjectID,
				"link_error", err, "cleanup_error", derr)
		}
		return res, fmt.Errorf("link login: %w", err)
	}

	if err := s.repo.MarkProvisioned(ctx, tx, req.ID, userID); err != nil {
		return res, err
	}

	s.deliver(ctx, tx, req, subject, userID, plain)

	res.Status, res.UserID, res.Password = StatusProvisioned, &userID, plain
	return res, nil
}

// deliver queues the welcome message. A failure here is logged and swallowed:
// the login exists and works, and losing the SMS is not a reason to roll back an
// account or to retry creating one.
func (s *Service) deliver(ctx context.Context, tx pgx.Tx, req Request, subject *Subject, userID uuid.UUID, plain string) {
	school := s.schoolName
	if school == "" {
		school = "your school"
	}

	var studentID *uuid.UUID
	if req.SubjectType == SubjectStudent {
		studentID = &req.SubjectID
	}

	body := fmt.Sprintf(
		"Welcome to %s. Sign in with %s and the one-time password %s. "+
			"You will be asked to change it immediately.",
		school, subject.Identifier(), plain)

	// dedupe_key is the provisioning row, so a retried job cannot send a second
	// welcome message carrying a password that is no longer the current one.
	if _, err := s.notifier.EnqueueOne(ctx, tx, subject.BranchID, studentID, &userID,
		subject.Phone, "identity.welcome", "Your "+school+" login", body,
		"welcome:"+req.ID.String(),
		[]string{"whatsapp", "sms", "email"}); err != nil {
		s.log.Warn("login created but welcome message not queued",
			"user_id", userID, "error", err)
	}
}

// Enqueue is what the api calls, inside the request transaction.
func (s *Service) Enqueue(ctx context.Context, tx pgx.Tx, subjectType string, subjectID, branchID uuid.UUID) error {
	return s.repo.Enqueue(ctx, tx, subjectType, subjectID, branchID)
}

// Backfill queues everyone who predates this stage.
func (s *Service) Backfill(ctx context.Context, tx pgx.Tx) (int64, error) {
	return s.repo.BackfillQueue(ctx, tx)
}

// ─── password generation ─────────────────────────────────────────────────────

// passwordAlphabet excludes the characters that get misread when a password is
// copied off a phone screen or read aloud over the phone to a parent: 0/O, 1/l/I,
// 5/S, 8/B. This costs ~0.5 bits per character and saves a support call.
const passwordAlphabet = "ACDEFGHJKMNPQRTUVWXYZabcdefghijkmnpqrstuvwxyz234679"

// passwordLength is 14 rather than the 8 the login endpoint enforces. These are
// machine-generated and never typed from memory, so there is no usability reason
// to be short, and they exist in an SMS until the person changes them.
const passwordLength = 14

// GeneratePassword returns a one-time password from crypto/rand.
//
// crypto/rand and not math/rand: these are real credentials, and a predictable
// generator would let anyone who knows when a student was admitted derive their
// password. rand.Int over the alphabet length avoids the modulo bias that
// `b[i] % len(alphabet)` would introduce.
func GeneratePassword() (string, error) {
	out := make([]byte, passwordLength)
	max := big.NewInt(int64(len(passwordAlphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generate password: %w", err)
		}
		out[i] = passwordAlphabet[n.Int64()]
	}
	return string(out), nil
}
