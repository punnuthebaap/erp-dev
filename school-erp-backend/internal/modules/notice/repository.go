package notice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("notice not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// Unqualified on purpose: this list is reused in INSERT ... RETURNING, where
// there is no table alias to qualify against and an "n." prefix is a
// missing-FROM-clause error rather than anything more informative.
const noticeCols = `
	id, branch_id, title, body, category, attachment_key, status,
	publish_at, published_at, expires_on::text, is_pinned, channels, created_at`

func scanNotice(row pgx.Row) (*Notice, error) {
	var n Notice
	if err := row.Scan(&n.ID, &n.BranchID, &n.Title, &n.Body, &n.Category, &n.AttachmentKey,
		&n.Status, &n.PublishAt, &n.PublishedAt, &n.ExpiresOn, &n.IsPinned, &n.Channels,
		&n.CreatedAt); err != nil {
		return nil, err
	}
	return &n, nil
}

// ─── authoring ───────────────────────────────────────────────────────────────

func (r *Repository) Create(ctx context.Context, tx pgx.Tx, branchID, sessionID, author uuid.UUID, req CreateRequest) (*Notice, error) {
	category := req.Category
	if category == "" {
		category = "general"
	}
	channels := req.Channels
	if len(channels) == 0 {
		channels = []string{"in_app", "push"}
	}

	var expires any
	if req.ExpiresOn != "" {
		expires = req.ExpiresOn
	}

	n, err := scanNotice(tx.QueryRow(ctx, `
		INSERT INTO notices (branch_id, session_id, title, body, category, attachment_key,
		                     expires_on, is_pinned, channels, created_by)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7::date, $8, $9::text[], $10)
		RETURNING `+noticeCols,
		branchID, sessionID, req.Title, req.Body, category, req.AttachmentKey,
		expires, req.IsPinned, channels, author))
	if err != nil {
		return nil, err
	}
	if err := r.ReplaceTargets(ctx, tx, n.ID, req.Targets); err != nil {
		return nil, err
	}
	n.Targets = req.Targets
	return n, nil
}

func (r *Repository) ReplaceTargets(ctx context.Context, tx pgx.Tx, noticeID uuid.UUID, targets []Target) error {
	if _, err := tx.Exec(ctx, `DELETE FROM notice_targets WHERE notice_id = $1`, noticeID); err != nil {
		return err
	}
	for _, t := range targets {
		var id, role any
		if t.TargetID != nil {
			id = t.TargetID.String()
		}
		if t.RoleKey != nil {
			role = *t.RoleKey
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO notice_targets (notice_id, target_type, target_id, role_key)
			VALUES ($1, $2, $3::uuid, $4)`, noticeID, t.TargetType, id, role); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) Targets(ctx context.Context, tx pgx.Tx, noticeID uuid.UUID) ([]Target, error) {
	rows, err := tx.Query(ctx, `
		SELECT t.target_type, t.target_id, t.role_key,
		       COALESCE(
		         c.name || '-' || sec.name,
		         cls.name,
		         st.first_name || COALESCE(' ' || st.last_name, ''),
		         stu.first_name || COALESCE(' ' || stu.last_name, ''),
		         '')
		  FROM notice_targets t
		  LEFT JOIN sections sec ON t.target_type = 'section' AND sec.id = t.target_id
		  LEFT JOIN classes  c   ON c.id = sec.class_id
		  LEFT JOIN classes  cls ON t.target_type = 'class'   AND cls.id = t.target_id
		  LEFT JOIN staff    st  ON t.target_type = 'staff'   AND st.id  = t.target_id
		  LEFT JOIN students stu ON t.target_type = 'student' AND stu.id = t.target_id
		 WHERE t.notice_id = $1`, noticeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Target{}
	for rows.Next() {
		var t Target
		var label string
		if err := rows.Scan(&t.TargetType, &t.TargetID, &t.RoleKey, &label); err != nil {
			return nil, err
		}
		switch {
		case label != "":
			t.Label = label
		case t.TargetType == "all":
			t.Label = "Everyone"
		case t.RoleKey != nil:
			t.Label = "All " + *t.RoleKey + "s"
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListAuthored is the notice-board management view: every notice on this campus
// in every status, with read counts.
func (r *Repository) ListAuthored(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID, status string) ([]Notice, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+noticeCols+`,
		       (SELECT count(*) FROM notice_reads nr WHERE nr.notice_id = n.id)
		  FROM notices n
		 WHERE ($1::uuid IS NULL OR n.branch_id = $1)
		   AND ($2 = '' OR n.status = $2)
		 ORDER BY n.is_pinned DESC, COALESCE(n.published_at, n.created_at) DESC
		 LIMIT 200`, branchID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Notice{}
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.BranchID, &n.Title, &n.Body, &n.Category, &n.AttachmentKey,
			&n.Status, &n.PublishAt, &n.PublishedAt, &n.ExpiresOn, &n.IsPinned, &n.Channels,
			&n.CreatedAt, &n.ReadCount); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Repository) Get(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Notice, error) {
	n, err := scanNotice(tx.QueryRow(ctx, `SELECT `+noticeCols+` FROM notices n WHERE n.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return n, err
}

func (r *Repository) Update(ctx context.Context, tx pgx.Tx, id uuid.UUID, req UpdateRequest) error {
	sets := []string{"updated_at = now()"}
	args := []any{id}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if req.Title != nil {
		add("title", *req.Title)
	}
	if req.Body != nil {
		add("body", *req.Body)
	}
	if req.Category != nil {
		add("category", *req.Category)
	}
	if req.IsPinned != nil {
		add("is_pinned", *req.IsPinned)
	}
	if req.ExpiresOn != nil {
		args = append(args, *req.ExpiresOn)
		sets = append(sets, fmt.Sprintf("expires_on = NULLIF($%d, '')::date", len(args)))
	}
	if len(req.Channels) > 0 {
		args = append(args, req.Channels)
		sets = append(sets, fmt.Sprintf("channels = $%d::text[]", len(args)))
	}

	tag, err := tx.Exec(ctx, `UPDATE notices SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) SetStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string, publishAt any, by uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE notices
		   SET status = $2,
		       publish_at = $3::timestamptz,
		       published_at = CASE WHEN $2 = 'published' THEN now() ELSE published_at END,
		       published_by = CASE WHEN $2 = 'published' THEN $4::uuid ELSE published_by END,
		       updated_at = now()
		 WHERE id = $1`, id, status, publishAt, by.String())
	return err
}

// ─── reading ─────────────────────────────────────────────────────────────────

// Audience is who the reader is, expressed in the terms notice_targets uses.
type Audience struct {
	RoleKey    string
	BranchID   *uuid.UUID
	StaffID    *uuid.UUID
	ClassIDs   []string
	SectionIDs []string
	StudentIDs []string
}

// ResolveAudience works out which classes, sections and students a reader is
// entitled to see notices for. Staff resolve to their staff id; students and
// parents resolve through enrolments, which is also what makes a parent of two
// children see both classes' notices without any special case.
func (r *Repository) ResolveAudience(ctx context.Context, tx pgx.Tx, userID uuid.UUID, roleKey string, branchID *uuid.UUID) (*Audience, error) {
	a := &Audience{RoleKey: roleKey, BranchID: branchID,
		ClassIDs: []string{}, SectionIDs: []string{}, StudentIDs: []string{}}

	var staffID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM staff WHERE user_id = $1 AND status <> 'left'`, userID).Scan(&staffID)
	if err == nil {
		a.StaffID = &staffID
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	rows, err := tx.Query(ctx, `
		SELECT en.class_id, en.section_id, s.id
		  FROM student_enrollments en
		  JOIN students s ON s.id = en.student_id
		  JOIN academic_sessions ses ON ses.id = en.session_id AND ses.is_active
		 WHERE s.user_id = $1
		    OR EXISTS (SELECT 1 FROM guardians g WHERE g.student_id = s.id AND g.user_id = $1)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var c, sec, stu uuid.UUID
		if err := rows.Scan(&c, &sec, &stu); err != nil {
			return nil, err
		}
		a.ClassIDs = append(a.ClassIDs, c.String())
		a.SectionIDs = append(a.SectionIDs, sec.String())
		a.StudentIDs = append(a.StudentIDs, stu.String())
	}
	return a, rows.Err()
}

// ListForReader returns the published notices this user is actually addressed
// by. The audience test is an EXISTS over notice_targets rather than a join, so
// a notice targeted three ways cannot appear three times.
func (r *Repository) ListForReader(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a *Audience) ([]Notice, error) {
	var staffID any
	if a.StaffID != nil {
		staffID = a.StaffID.String()
	}

	rows, err := tx.Query(ctx, `
		SELECT `+noticeCols+`,
		       EXISTS (SELECT 1 FROM notice_reads nr WHERE nr.notice_id = n.id AND nr.user_id = $1)
		  FROM notices n
		 WHERE n.status = 'published'
		   AND ($2::uuid IS NULL OR n.branch_id = $2)
		   AND (n.expires_on IS NULL OR n.expires_on >= current_date)
		   AND EXISTS (
		       SELECT 1 FROM notice_targets t
		        WHERE t.notice_id = n.id
		          AND (
		            t.target_type = 'all'
		            OR (t.target_type = 'role'    AND t.role_key = $3)
		            OR (t.target_type = 'class'   AND t.target_id = ANY($4::uuid[]))
		            OR (t.target_type = 'section' AND t.target_id = ANY($5::uuid[]))
		            OR (t.target_type = 'student' AND t.target_id = ANY($6::uuid[]))
		            OR (t.target_type = 'staff'   AND t.target_id = $7::uuid)
		          ))
		 ORDER BY n.is_pinned DESC, n.published_at DESC
		 LIMIT 100`,
		userID, a.BranchID, a.RoleKey, a.ClassIDs, a.SectionIDs, a.StudentIDs, staffID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Notice{}
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.BranchID, &n.Title, &n.Body, &n.Category, &n.AttachmentKey,
			&n.Status, &n.PublishAt, &n.PublishedAt, &n.ExpiresOn, &n.IsPinned, &n.Channels,
			&n.CreatedAt, &n.IsRead); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Repository) MarkRead(ctx context.Context, tx pgx.Tx, noticeID, userID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notice_reads (notice_id, user_id) VALUES ($1, $2)
		ON CONFLICT (notice_id, user_id) DO NOTHING`, noticeID, userID)
	return err
}

// ─── fan-out ─────────────────────────────────────────────────────────────────

// Recipients resolves a notice's targets into concrete people.
//
// Everything is resolved from tenant tables only — never control.users. A school
// promoted to the Bridge or Silo tier has its data in a different database, so a
// join to the control schema would work in development and fail in production
// for exactly the largest customers.
//
// That constraint is why a 'role' target only accepts audiences the tenant
// schema can express: student, parent and staff. Addressing "all accountants"
// needs the control database and is deliberately not offered.
func (r *Repository) Recipients(ctx context.Context, tx pgx.Tx, noticeID, branchID uuid.UUID) ([]Recipient, error) {
	targets, err := r.Targets(ctx, tx, noticeID)
	if err != nil {
		return nil, err
	}

	var wantStaff, wantStudents, wantParents bool
	classIDs, sectionIDs, studentIDs, staffIDs := []string{}, []string{}, []string{}, []string{}

	for _, t := range targets {
		switch t.TargetType {
		case "all":
			wantStaff, wantStudents, wantParents = true, true, true
		case "role":
			switch *t.RoleKey {
			case "student":
				wantStudents = true
			case "parent":
				wantParents = true
			default:
				wantStaff = true
			}
		case "class":
			classIDs = append(classIDs, t.TargetID.String())
		case "section":
			sectionIDs = append(sectionIDs, t.TargetID.String())
		case "student":
			studentIDs = append(studentIDs, t.TargetID.String())
		case "staff":
			staffIDs = append(staffIDs, t.TargetID.String())
		}
	}

	seen := map[string]bool{}
	out := []Recipient{}
	collect := func(rows pgx.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var rec Recipient
			if err := rows.Scan(&rec.UserID, &rec.StudentID, &rec.Phone, &rec.Email); err != nil {
				return err
			}
			// One person addressed by three targets gets one message.
			key := rec.Phone + "|" + rec.Email
			if rec.UserID != nil {
				key = rec.UserID.String()
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, rec)
		}
		return rows.Err()
	}

	// Guardians of the addressed students. Primary guardian only: a fee circular
	// sent twice to a household reads as a system that does not know its users.
	if wantParents || len(classIDs)+len(sectionIDs)+len(studentIDs) > 0 {
		rows, err := tx.Query(ctx, `
			SELECT DISTINCT ON (s.id) g.user_id, s.id, COALESCE(g.phone, ''), COALESCE(g.email::text, '')
			  FROM students s
			  JOIN guardians g ON g.student_id = s.id
			  LEFT JOIN student_enrollments en ON en.student_id = s.id
			  LEFT JOIN academic_sessions ses ON ses.id = en.session_id AND ses.is_active
			 WHERE s.branch_id = $1 AND s.status = 'active'
			   AND ($2 OR en.class_id = ANY($3::uuid[]) OR en.section_id = ANY($4::uuid[])
			        OR s.id = ANY($5::uuid[]))
			 ORDER BY s.id, g.is_primary DESC`,
			branchID, wantParents, classIDs, sectionIDs, studentIDs)
		if err != nil {
			return nil, err
		}
		if err := collect(rows); err != nil {
			return nil, err
		}
	}

	// Students with their own login.
	if wantStudents || len(classIDs)+len(sectionIDs)+len(studentIDs) > 0 {
		rows, err := tx.Query(ctx, `
			SELECT s.user_id, s.id, COALESCE(s.phone, ''), COALESCE(s.email::text, '')
			  FROM students s
			  LEFT JOIN student_enrollments en ON en.student_id = s.id
			  LEFT JOIN academic_sessions ses ON ses.id = en.session_id AND ses.is_active
			 WHERE s.branch_id = $1 AND s.status = 'active' AND s.user_id IS NOT NULL
			   AND ($2 OR en.class_id = ANY($3::uuid[]) OR en.section_id = ANY($4::uuid[])
			        OR s.id = ANY($5::uuid[]))`,
			branchID, wantStudents, classIDs, sectionIDs, studentIDs)
		if err != nil {
			return nil, err
		}
		if err := collect(rows); err != nil {
			return nil, err
		}
	}

	if wantStaff || len(staffIDs) > 0 {
		rows, err := tx.Query(ctx, `
			SELECT st.user_id, NULL::uuid, COALESCE(st.phone, ''), COALESCE(st.email::text, '')
			  FROM staff st
			 WHERE st.branch_id = $1 AND st.status <> 'left'
			   AND ($2 OR st.id = ANY($3::uuid[]))`, branchID, wantStaff, staffIDs)
		if err != nil {
			return nil, err
		}
		if err := collect(rows); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// Enqueue writes the outbox rows for one notice. dedupe_key is derived from the
// notice and the recipient, so re-publishing or a retried job cannot send the
// same circular twice.
func (r *Repository) Enqueue(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, n *Notice, recipients []Recipient) (int, error) {
	if len(recipients) == 0 {
		return 0, nil
	}

	users := make([]string, 0, len(recipients))
	students := make([]string, 0, len(recipients))
	phones := make([]string, 0, len(recipients))
	emails := make([]string, 0, len(recipients))
	keys := make([]string, 0, len(recipients))

	for i, rec := range recipients {
		u := ""
		if rec.UserID != nil {
			u = rec.UserID.String()
		}
		s := ""
		if rec.StudentID != nil {
			s = rec.StudentID.String()
		}
		users = append(users, u)
		students = append(students, s)
		phones = append(phones, rec.Phone)
		emails = append(emails, rec.Email)
		// Falls back to the index when a recipient has no login and no phone —
		// still stable across retries of the same publish.
		id := u
		if id == "" {
			id = rec.Phone
		}
		if id == "" {
			id = fmt.Sprintf("i%d", i)
		}
		keys = append(keys, "notice:"+n.ID.String()+":"+id)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO notifications
		    (branch_id, user_id, student_id, phone, email, kind, subject, body, channels, payload, dedupe_key)
		SELECT $1::uuid, NULLIF(m.user_id, '')::uuid, NULLIF(m.student_id, '')::uuid,
		       NULLIF(m.phone, ''), NULLIF(m.email, '')::citext,
		       'notice', $2, $3, $4::text[],
		       jsonb_build_object('notice_id', $5::text, 'category', $6::text),
		       m.dedupe_key
		  FROM unnest($7::text[], $8::text[], $9::text[], $10::text[], $11::text[])
		       AS m(user_id, student_id, phone, email, dedupe_key)
		ON CONFLICT (dedupe_key) WHERE dedupe_key IS NOT NULL DO NOTHING`,
		branchID.String(), n.Title, n.Body, n.Channels, n.ID.String(), n.Category,
		users, students, phones, emails, keys)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// EnqueueOne is the single-recipient path used by absence alerts and, later, fee
// reminders. Same table, same retry policy, same dedupe rule.
// userID is as load-bearing as phone: the in_app channel resolves through it, so
// omitting it makes in_app permanently unreachable and a guardian who uses the
// app gets recorded as uncontactable while staring at their inbox.
func (r *Repository) EnqueueOne(ctx context.Context, tx pgx.Tx, branchID uuid.UUID,
	studentID, userID *uuid.UUID, phone, kind, subject, body, dedupeKey string,
	channels []string) (bool, error) {

	var student, user any
	if studentID != nil {
		student = studentID.String()
	}
	if userID != nil {
		user = userID.String()
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO notifications
		    (branch_id, student_id, user_id, phone, kind, subject, body, channels, dedupe_key)
		VALUES ($1, $2::uuid, $3::uuid, NULLIF($4, ''), $5, $6, $7, $8::text[], $9)
		ON CONFLICT (dedupe_key) WHERE dedupe_key IS NOT NULL DO NOTHING`,
		branchID, student, user, phone, kind, subject, body, channels, dedupeKey)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ─── dispatch ────────────────────────────────────────────────────────────────

// ClaimPending takes the next batch off the outbox.
//
// FOR UPDATE SKIP LOCKED is what makes this safe to run on more than one worker:
// two dispatchers claim disjoint batches instead of racing, and neither blocks.
// Without SKIP LOCKED the second worker waits on the first's transaction and the
// concurrency is a lie.
func (r *Repository) ClaimPending(ctx context.Context, tx pgx.Tx, limit int) ([]Pending, error) {
	rows, err := tx.Query(ctx, `
		WITH claimed AS (
			SELECT id FROM notifications
			 WHERE status = 'pending' AND attempts < 5
			 ORDER BY created_at
			 LIMIT $1
			 FOR UPDATE SKIP LOCKED
		)
		UPDATE notifications n
		   SET attempts = n.attempts + 1
		  FROM claimed c
		 WHERE n.id = c.id
		RETURNING n.id, n.kind, COALESCE(n.subject, ''), n.body,
		          COALESCE(n.phone, ''), COALESCE(n.email::text, ''), n.channels,
		          n.user_id IS NOT NULL,
		          COALESCE((SELECT array_agg(d.token) FROM device_tokens d WHERE d.user_id = n.user_id), '{}')`,
		limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Pending{}
	for rows.Next() {
		var p Pending
		if err := rows.Scan(&p.ID, &p.Kind, &p.Subject, &p.Body, &p.Phone, &p.Email,
			&p.Channels, &p.HasUser, &p.Tokens); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repository) MarkSent(ctx context.Context, tx pgx.Tx, id uuid.UUID, channel, ref, declined string) error {
	_, err := tx.Exec(ctx, `
		UPDATE notifications
		   SET status = 'sent', channel = $2, provider_ref = NULLIF($3, ''),
		       last_error = NULLIF($4, ''), sent_at = now()
		 WHERE id = $1`, id, channel, ref, declined)
	return err
}

// MarkTerminal covers both "nothing could reach them" (skipped) and "everything
// errored and we are out of attempts" (failed). Neither is retried again.
func (r *Repository) MarkTerminal(ctx context.Context, tx pgx.Tx, id uuid.UUID, status, reason string) error {
	_, err := tx.Exec(ctx, `
		UPDATE notifications SET status = $2, last_error = $3 WHERE id = $1`, id, status, reason)
	return err
}

// Release puts a row back for another attempt. Rows that have burned all their
// attempts are failed here rather than being left pending forever.
func (r *Repository) Release(ctx context.Context, tx pgx.Tx, id uuid.UUID, reason string) error {
	_, err := tx.Exec(ctx, `
		UPDATE notifications
		   SET last_error = $2,
		       status = CASE WHEN attempts >= 5 THEN 'failed' ELSE 'pending' END
		 WHERE id = $1`, id, reason)
	return err
}

// DueScheduled returns notices whose publish_at has passed.
func (r *Repository) DueScheduled(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT id FROM notices WHERE status = 'scheduled' AND publish_at <= now() LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ─── inbox ───────────────────────────────────────────────────────────────────

func (r *Repository) Inbox(ctx context.Context, tx pgx.Tx, userID uuid.UUID, limit int) ([]Notification, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, kind, subject, body, channel, status, created_at, read_at
		  FROM notifications
		 WHERE user_id = $1 AND status IN ('sent', 'read')
		 ORDER BY created_at DESC
		 LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Kind, &n.Subject, &n.Body, &n.Channel, &n.Status,
			&n.CreatedAt, &n.ReadAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Repository) MarkNotificationRead(ctx context.Context, tx pgx.Tx, id, userID uuid.UUID) error {
	tag, err := tx.Exec(ctx, `
		UPDATE notifications SET status = 'read', read_at = now()
		 WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) UnreadCount(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM notifications WHERE user_id = $1 AND status = 'sent'`, userID).Scan(&n)
	return n, err
}

func (r *Repository) RegisterDevice(ctx context.Context, tx pgx.Tx, userID uuid.UUID, req DeviceRequest) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO device_tokens (user_id, token, platform)
		VALUES ($1, $2, $3)
		ON CONFLICT (token) DO UPDATE
		   SET user_id = EXCLUDED.user_id, last_seen_at = now()`, userID, req.Token, req.Platform)
	return err
}

func (r *Repository) ForgetDevice(ctx context.Context, tx pgx.Tx, token string) error {
	_, err := tx.Exec(ctx, `DELETE FROM device_tokens WHERE token = $1`, token)
	return err
}
