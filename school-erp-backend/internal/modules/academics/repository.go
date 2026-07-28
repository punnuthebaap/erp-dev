package academics

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// ─── classes ─────────────────────────────────────────────────────────────────

// ListClasses returns classes with their sections and live student counts in two
// queries rather than one per class. At 60+ classes across a branch the naive
// version is a textbook N+1.
func (r *Repository) ListClasses(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, branchID *uuid.UUID) ([]Class, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.id, c.branch_id, c.session_id, c.name, c.level, c.created_at,
		       COALESCE(e.cnt, 0)
		  FROM classes c
		  LEFT JOIN (
		        SELECT class_id, count(*) AS cnt
		          FROM student_enrollments
		         WHERE status = 'enrolled'
		         GROUP BY class_id
		  ) e ON e.class_id = c.id
		 WHERE c.session_id = $1
		   AND ($2::uuid IS NULL OR c.branch_id = $2)
		 ORDER BY c.level, c.name`, sessionID, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	classes := []Class{}
	index := map[uuid.UUID]int{}
	for rows.Next() {
		var c Class
		if err := rows.Scan(&c.ID, &c.BranchID, &c.SessionID, &c.Name, &c.Level, &c.CreatedAt, &c.StudentCount); err != nil {
			return nil, err
		}
		c.Sections = []Section{}
		index[c.ID] = len(classes)
		classes = append(classes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(classes) == 0 {
		return classes, nil
	}

	// []string, not []uuid.UUID.
	//
	// We run pgx in QueryExecModeExec (see platform/database/postgres.go — it is
	// what stops cross-tenant statement-cache reuse), so there is no statement
	// description and pgx cannot look up an OID for a []uuid.UUID slice. It fails
	// client-side, before the query is ever sent: "unable to encode []uuid.UUID
	// ... (OID 0)". A []string encodes as text[] unaided, and the ::uuid[] cast
	// below converts it server-side.
	//
	// Single uuid.UUID parameters are fine; only slices need this.
	ids := make([]string, 0, len(classes))
	for _, c := range classes {
		ids = append(ids, c.ID.String())
	}

	srows, err := tx.Query(ctx, `
		SELECT s.id, s.class_id, s.name, s.capacity, s.class_teacher_id,
		       CASE WHEN st.id IS NULL THEN NULL
		            ELSE trim(st.first_name || ' ' || COALESCE(st.last_name, '')) END,
		       s.room, s.created_at, COALESCE(e.cnt, 0)
		  FROM sections s
		  LEFT JOIN staff st ON st.id = s.class_teacher_id
		  LEFT JOIN (
		        SELECT section_id, count(*) AS cnt
		          FROM student_enrollments
		         WHERE status = 'enrolled'
		         GROUP BY section_id
		  ) e ON e.section_id = s.id
		 -- The ::uuid[] cast is required, not decorative. We run pgx in
		 -- QueryExecModeExec (see platform/database/postgres.go — it prevents
		 -- cross-tenant statement-cache reuse), so there is no statement
		 -- description for pgx to infer parameter types from. Without the cast
		 -- this fails at runtime with "unable to encode []uuid.UUID ... (OID 0)".
		 -- Every array parameter in this codebase needs the same treatment.
		 WHERE s.class_id = ANY($1::uuid[])
		 ORDER BY s.name`, ids)
	if err != nil {
		return nil, err
	}
	defer srows.Close()

	for srows.Next() {
		var s Section
		if err := srows.Scan(&s.ID, &s.ClassID, &s.Name, &s.Capacity, &s.ClassTeacherID,
			&s.ClassTeacher, &s.Room, &s.CreatedAt, &s.StudentCount); err != nil {
			return nil, err
		}
		if i, ok := index[s.ClassID]; ok {
			classes[i].Sections = append(classes[i].Sections, s)
		}
	}
	return classes, srows.Err()
}

func (r *Repository) CreateClass(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID, req CreateClassRequest) (*Class, error) {
	var c Class
	err := tx.QueryRow(ctx, `
		INSERT INTO classes (branch_id, session_id, name, level)
		VALUES ($1, $2, $3, $4)
		RETURNING id, branch_id, session_id, name, level, created_at`,
		branchID, sessionID, req.Name, req.Level,
	).Scan(&c.ID, &c.BranchID, &c.SessionID, &c.Name, &c.Level, &c.CreatedAt)
	if err != nil {
		return nil, err
	}
	c.Sections = []Section{}
	return &c, nil
}

func (r *Repository) ClassBranch(ctx context.Context, tx pgx.Tx, classID uuid.UUID) (uuid.UUID, error) {
	var branchID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT branch_id FROM classes WHERE id = $1`, classID).Scan(&branchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return branchID, err
}

// ─── sections ────────────────────────────────────────────────────────────────

func (r *Repository) CreateSection(ctx context.Context, tx pgx.Tx, classID uuid.UUID, req CreateSectionRequest) (*Section, error) {
	var s Section
	err := tx.QueryRow(ctx, `
		INSERT INTO sections (class_id, name, capacity, class_teacher_id, room)
		VALUES ($1, $2, $3, $4, NULLIF($5,''))
		RETURNING id, class_id, name, capacity, class_teacher_id, room, created_at`,
		classID, req.Name, req.Capacity, req.ClassTeacherID, req.Room,
	).Scan(&s.ID, &s.ClassID, &s.Name, &s.Capacity, &s.ClassTeacherID, &s.Room, &s.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) ListSections(ctx context.Context, tx pgx.Tx, classID uuid.UUID) ([]Section, error) {
	rows, err := tx.Query(ctx, `
		SELECT s.id, s.class_id, s.name, s.capacity, s.class_teacher_id,
		       CASE WHEN st.id IS NULL THEN NULL
		            ELSE trim(st.first_name || ' ' || COALESCE(st.last_name, '')) END,
		       s.room, s.created_at, COALESCE(e.cnt, 0)
		  FROM sections s
		  LEFT JOIN staff st ON st.id = s.class_teacher_id
		  LEFT JOIN (
		        SELECT section_id, count(*) AS cnt FROM student_enrollments
		         WHERE status = 'enrolled' GROUP BY section_id
		  ) e ON e.section_id = s.id
		 WHERE s.class_id = $1
		 ORDER BY s.name`, classID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Section{}
	for rows.Next() {
		var s Section
		if err := rows.Scan(&s.ID, &s.ClassID, &s.Name, &s.Capacity, &s.ClassTeacherID,
			&s.ClassTeacher, &s.Room, &s.CreatedAt, &s.StudentCount); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ─── subjects ────────────────────────────────────────────────────────────────

func (r *Repository) ListSubjects(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID) ([]Subject, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, branch_id, code, name, type, is_graded, created_at
		  FROM subjects
		 WHERE ($1::uuid IS NULL OR branch_id = $1)
		 ORDER BY type, name`, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Subject{}
	for rows.Next() {
		var s Subject
		if err := rows.Scan(&s.ID, &s.BranchID, &s.Code, &s.Name, &s.Type, &s.IsGraded, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repository) CreateSubject(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, req CreateSubjectRequest) (*Subject, error) {
	typ := req.Type
	if typ == "" {
		typ = "core"
	}
	graded := true
	if req.IsGraded != nil {
		graded = *req.IsGraded
	}

	var s Subject
	err := tx.QueryRow(ctx, `
		INSERT INTO subjects (branch_id, code, name, type, is_graded)
		VALUES ($1, upper($2), $3, $4, $5)
		RETURNING id, branch_id, code, name, type, is_graded, created_at`,
		branchID, req.Code, req.Name, typ, graded,
	).Scan(&s.ID, &s.BranchID, &s.Code, &s.Name, &s.Type, &s.IsGraded, &s.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) AssignSubject(ctx context.Context, tx pgx.Tx, classID uuid.UUID, req AssignSubjectRequest) error {
	// section_id NULL means "all sections of this class"; the unique index
	// COALESCEs it so re-assigning the same pair updates instead of duplicating.
	_, err := tx.Exec(ctx, `
		INSERT INTO class_subjects (class_id, subject_id, teacher_id, section_id, is_optional)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (class_id, subject_id,
		             COALESCE(section_id, '00000000-0000-0000-0000-000000000000'::uuid))
		DO UPDATE SET teacher_id = EXCLUDED.teacher_id,
		              is_optional = EXCLUDED.is_optional`,
		classID, req.SubjectID, req.TeacherID, req.SectionID, req.IsOptional)
	return err
}
