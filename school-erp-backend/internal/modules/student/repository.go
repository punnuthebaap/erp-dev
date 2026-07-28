package student

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("student not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

const selectCols = `
	s.id, s.branch_id, s.user_id, s.admission_no, s.admission_date::text,
	s.first_name, s.last_name, s.gender, s.date_of_birth::text, s.blood_group,
	cat.name, h.name, s.religion, s.apaar_id, s.phone, s.email::text,
	s.address, s.city, s.photo_key, s.status, s.created_at,
	e.class_id, c.name, e.section_id, sec.name, e.roll_no`

// The enrolment join is LEFT so a student whose session ended still appears in
// lists — they simply have no current placement.
const fromJoins = `
	FROM students s
	LEFT JOIN student_categories cat ON cat.id = s.category_id
	LEFT JOIN houses h               ON h.id   = s.house_id
	LEFT JOIN student_enrollments e  ON e.student_id = s.id AND e.session_id = $1
	LEFT JOIN classes c              ON c.id = e.class_id
	LEFT JOIN sections sec           ON sec.id = e.section_id`

func scanStudent(row pgx.Row) (*Student, error) {
	var s Student
	err := row.Scan(&s.ID, &s.BranchID, &s.UserID, &s.AdmissionNo, &s.AdmissionDate,
		&s.FirstName, &s.LastName, &s.Gender, &s.DateOfBirth, &s.BloodGroup,
		&s.Category, &s.House, &s.Religion, &s.ApaarID, &s.Phone, &s.Email,
		&s.Address, &s.City, &s.PhotoKey, &s.Status, &s.CreatedAt,
		&s.ClassID, &s.ClassName, &s.SectionID, &s.Section, &s.RollNo)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// ownerUserID, when set, restricts results to the student whose login it is or
// whose guardian it is — the 'own' scope granted to student and parent roles.
func (r *Repository) List(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, branchID *uuid.UUID, ownerUserID *uuid.UUID, q ListQuery) ([]Student, int64, error) {
	args := []any{sessionID, branchID}
	where := []string{"($2::uuid IS NULL OR s.branch_id = $2)"}

	if q.Status != "" {
		args = append(args, q.Status)
		where = append(where, fmt.Sprintf("s.status = $%d", len(args)))
	} else {
		where = append(where, "s.status = 'active'")
	}
	if q.ClassID != nil {
		args = append(args, *q.ClassID)
		where = append(where, fmt.Sprintf("e.class_id = $%d", len(args)))
	}
	if q.SectionID != nil {
		args = append(args, *q.SectionID)
		where = append(where, fmt.Sprintf("e.section_id = $%d", len(args)))
	}
	if q.Search != "" {
		args = append(args, "%"+strings.ToLower(q.Search)+"%")
		where = append(where, fmt.Sprintf(
			`(lower(s.first_name || ' ' || COALESCE(s.last_name,'')) LIKE $%d
			  OR lower(s.admission_no) LIKE $%d
			  OR s.phone LIKE $%d)`, len(args), len(args), len(args)))
	}
	if ownerUserID != nil {
		args = append(args, *ownerUserID)
		where = append(where, fmt.Sprintf(
			`(s.user_id = $%d OR EXISTS (
			      SELECT 1 FROM guardians g WHERE g.student_id = s.id AND g.user_id = $%d))`,
			len(args), len(args)))
	}

	args = append(args, q.PerPage, (q.Page-1)*q.PerPage)
	sql := fmt.Sprintf(`
		SELECT %s, count(*) OVER () AS total
		%s
		WHERE %s
		ORDER BY c.level NULLS LAST, sec.name NULLS LAST,
		         NULLIF(regexp_replace(COALESCE(e.roll_no,''), '\D', '', 'g'), '')::int NULLS LAST,
		         s.first_name
		LIMIT $%d OFFSET $%d`,
		selectCols, fromJoins, strings.Join(where, " AND "), len(args)-1, len(args))

	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Student{}
	var total int64
	for rows.Next() {
		var s Student
		if err := rows.Scan(&s.ID, &s.BranchID, &s.UserID, &s.AdmissionNo, &s.AdmissionDate,
			&s.FirstName, &s.LastName, &s.Gender, &s.DateOfBirth, &s.BloodGroup,
			&s.Category, &s.House, &s.Religion, &s.ApaarID, &s.Phone, &s.Email,
			&s.Address, &s.City, &s.PhotoKey, &s.Status, &s.CreatedAt,
			&s.ClassID, &s.ClassName, &s.SectionID, &s.Section, &s.RollNo, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

func (r *Repository) Get(ctx context.Context, tx pgx.Tx, sessionID, id uuid.UUID) (*Student, error) {
	s, err := scanStudent(tx.QueryRow(ctx,
		`SELECT `+selectCols+fromJoins+` WHERE s.id = $2`, sessionID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	guardians, err := r.ListGuardians(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	s.Guardians = guardians
	return s, nil
}

func (r *Repository) Create(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, admissionNo string, req AdmitRequest) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO students (
			branch_id, admission_no, admission_date, first_name, last_name, gender,
			date_of_birth, blood_group, category_id, house_id, religion, apaar_id,
			phone, email, address, city, state, pincode)
		VALUES ($1, $2, COALESCE(NULLIF($3,'')::date, current_date), $4, NULLIF($5,''),
		        NULLIF($6,''), NULLIF($7,'')::date, NULLIF($8,''), $9, $10,
		        NULLIF($11,''), NULLIF($12,''), NULLIF($13,''), NULLIF($14,'')::citext,
		        NULLIF($15,''), NULLIF($16,''), NULLIF($17,''), NULLIF($18,''))
		RETURNING id`,
		branchID, admissionNo, req.AdmissionDate, req.FirstName, req.LastName, req.Gender,
		req.DateOfBirth, req.BloodGroup, req.CategoryID, req.HouseID, req.Religion,
		req.ApaarID, req.Phone, req.Email, req.Address, req.City, req.State, req.Pincode,
	).Scan(&id)
	return id, err
}

// NextAdmissionNo derives the next number for a branch. Best effort under
// concurrency — the unique index on admission_no is the real guard, and a
// caller that hits a conflict should retry.
func (r *Repository) NextAdmissionNo(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, prefix string) (string, error) {
	var next int
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(NULLIF(regexp_replace(admission_no, '\D', '', 'g'), '')::bigint), 0) + 1
		  FROM students WHERE branch_id = $1`, branchID).Scan(&next)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%05d", prefix, next), nil
}

func (r *Repository) Enroll(ctx context.Context, tx pgx.Tx, studentID, sessionID, classID, sectionID uuid.UUID, rollNo string) (*Enrollment, error) {
	var e Enrollment
	err := tx.QueryRow(ctx, `
		INSERT INTO student_enrollments (student_id, session_id, class_id, section_id, roll_no)
		VALUES ($1, $2, $3, $4, NULLIF($5,''))
		ON CONFLICT (student_id, session_id)
		DO UPDATE SET class_id = EXCLUDED.class_id,
		              section_id = EXCLUDED.section_id,
		              roll_no = EXCLUDED.roll_no,
		              updated_at = now()
		RETURNING id, student_id, session_id, class_id, section_id, roll_no, status, enrolled_on::text`,
		studentID, sessionID, classID, sectionID, rollNo,
	).Scan(&e.ID, &e.StudentID, &e.SessionID, &e.ClassID, &e.SectionID, &e.RollNo, &e.Status, &e.EnrolledOn)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// SectionBelongsToClass stops a placement that names a section from a different
// class. Both ids are valid on their own, so only this check catches it.
func (r *Repository) SectionBelongsToClass(ctx context.Context, tx pgx.Tx, classID, sectionID uuid.UUID) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM sections WHERE id = $1 AND class_id = $2)`,
		sectionID, classID).Scan(&ok)
	return ok, err
}

func (r *Repository) ClassBranch(ctx context.Context, tx pgx.Tx, classID uuid.UUID) (uuid.UUID, error) {
	var b uuid.UUID
	err := tx.QueryRow(ctx, `SELECT branch_id FROM classes WHERE id = $1`, classID).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return b, err
}

func (r *Repository) Update(ctx context.Context, tx pgx.Tx, id uuid.UUID, req UpdateRequest) error {
	set := []string{}
	args := []any{}
	add := func(col string, val any) {
		args = append(args, val)
		set = append(set, fmt.Sprintf("%s = $%d", col, len(args)))
	}

	if req.FirstName != nil {
		add("first_name", *req.FirstName)
	}
	if req.LastName != nil {
		add("last_name", *req.LastName)
	}
	if req.Gender != nil {
		add("gender", *req.Gender)
	}
	if req.DateOfBirth != nil {
		args = append(args, *req.DateOfBirth)
		set = append(set, fmt.Sprintf("date_of_birth = NULLIF($%d,'')::date", len(args)))
	}
	if req.BloodGroup != nil {
		add("blood_group", *req.BloodGroup)
	}
	if req.Religion != nil {
		add("religion", *req.Religion)
	}
	if req.ApaarID != nil {
		add("apaar_id", *req.ApaarID)
	}
	if req.Phone != nil {
		add("phone", *req.Phone)
	}
	if req.Email != nil {
		args = append(args, *req.Email)
		set = append(set, fmt.Sprintf("email = NULLIF($%d,'')::citext", len(args)))
	}
	if req.Address != nil {
		add("address", *req.Address)
	}
	if req.City != nil {
		add("city", *req.City)
	}
	if req.CategoryID != nil {
		add("category_id", *req.CategoryID)
	}
	if req.HouseID != nil {
		add("house_id", *req.HouseID)
	}
	if req.Status != nil {
		add("status", *req.Status)
	}
	if len(set) == 0 {
		return nil
	}
	set = append(set, "updated_at = now()")

	args = append(args, id)
	tag, err := tx.Exec(ctx,
		fmt.Sprintf("UPDATE students SET %s WHERE id = $%d", strings.Join(set, ", "), len(args)), args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── guardians ───────────────────────────────────────────────────────────────

func (r *Repository) ListGuardians(ctx context.Context, tx pgx.Tx, studentID uuid.UUID) ([]Guardian, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, student_id, user_id, relation, name, phone, email::text, occupation, is_primary
		  FROM guardians WHERE student_id = $1
		 ORDER BY is_primary DESC, relation`, studentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Guardian{}
	for rows.Next() {
		var g Guardian
		if err := rows.Scan(&g.ID, &g.StudentID, &g.UserID, &g.Relation, &g.Name,
			&g.Phone, &g.Email, &g.Occupation, &g.IsPrimary); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *Repository) AddGuardian(ctx context.Context, tx pgx.Tx, studentID uuid.UUID, req GuardianRequest) (*Guardian, error) {
	// Only one primary guardian per student, enforced by a partial unique index.
	// Demote the incumbent first rather than letting the insert fail.
	if req.IsPrimary {
		if _, err := tx.Exec(ctx,
			`UPDATE guardians SET is_primary = false WHERE student_id = $1 AND is_primary`,
			studentID); err != nil {
			return nil, err
		}
	}

	var g Guardian
	err := tx.QueryRow(ctx, `
		INSERT INTO guardians (student_id, relation, name, phone, email, occupation, is_primary)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,'')::citext, NULLIF($6,''), $7)
		RETURNING id, student_id, user_id, relation, name, phone, email::text, occupation, is_primary`,
		studentID, req.Relation, req.Name, req.Phone, req.Email, req.Occupation, req.IsPrimary,
	).Scan(&g.ID, &g.StudentID, &g.UserID, &g.Relation, &g.Name, &g.Phone, &g.Email,
		&g.Occupation, &g.IsPrimary)
	if err != nil {
		return nil, err
	}
	return &g, nil
}
