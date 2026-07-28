package staff

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("staff not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

const selectCols = `
	s.id, s.branch_id, s.user_id, s.employee_code, s.first_name, s.last_name,
	s.gender, s.date_of_birth::text, s.date_of_joining::text,
	d.name, dg.name, s.qualification, s.phone, s.email::text, s.blood_group,
	s.address, s.city, s.photo_key, s.status, s.created_at`

const fromJoins = `
	FROM staff s
	LEFT JOIN departments  d  ON d.id  = s.department_id
	LEFT JOIN designations dg ON dg.id = s.designation_id`

func scan(row pgx.Row) (*Staff, error) {
	var s Staff
	err := row.Scan(&s.ID, &s.BranchID, &s.UserID, &s.EmployeeCode, &s.FirstName, &s.LastName,
		&s.Gender, &s.DateOfBirth, &s.DateOfJoining, &s.Department, &s.Designation,
		&s.Qualification, &s.Phone, &s.Email, &s.BloodGroup, &s.Address, &s.City,
		&s.PhotoKey, &s.Status, &s.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// List is paginated because a large school has 300+ staff and the front end
// renders a table, not a dropdown. Total is returned in the same round trip via
// a window function rather than a second COUNT query.
func (r *Repository) List(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID, q ListQuery) ([]Staff, int64, error) {
	where := []string{"($1::uuid IS NULL OR s.branch_id = $1)"}
	args := []any{branchID}

	if q.Status != "" {
		args = append(args, q.Status)
		where = append(where, fmt.Sprintf("s.status = $%d", len(args)))
	} else {
		where = append(where, "s.status <> 'left'")
	}

	if q.Search != "" {
		args = append(args, "%"+strings.ToLower(q.Search)+"%")
		where = append(where, fmt.Sprintf(
			`(lower(s.first_name || ' ' || COALESCE(s.last_name,'')) LIKE $%d
			  OR lower(s.employee_code) LIKE $%d
			  OR s.phone LIKE $%d)`, len(args), len(args), len(args)))
	}

	args = append(args, q.PerPage, (q.Page-1)*q.PerPage)
	sql := fmt.Sprintf(`
		SELECT %s, count(*) OVER () AS total
		%s
		WHERE %s
		ORDER BY s.first_name, s.last_name
		LIMIT $%d OFFSET $%d`,
		selectCols, fromJoins, strings.Join(where, " AND "), len(args)-1, len(args))

	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Staff{}
	var total int64
	for rows.Next() {
		var s Staff
		if err := rows.Scan(&s.ID, &s.BranchID, &s.UserID, &s.EmployeeCode, &s.FirstName, &s.LastName,
			&s.Gender, &s.DateOfBirth, &s.DateOfJoining, &s.Department, &s.Designation,
			&s.Qualification, &s.Phone, &s.Email, &s.BloodGroup, &s.Address, &s.City,
			&s.PhotoKey, &s.Status, &s.CreatedAt, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

func (r *Repository) Get(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Staff, error) {
	s, err := scan(tx.QueryRow(ctx, `SELECT `+selectCols+fromJoins+` WHERE s.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

// Teachers powers the "class teacher" and "subject teacher" pickers. Only active
// staff — assigning a class to someone who has left is always a mistake.
func (r *Repository) Teachers(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID) ([]Lookup, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, trim(first_name || ' ' || COALESCE(last_name, ''))
		  FROM staff
		 WHERE status = 'active' AND ($1::uuid IS NULL OR branch_id = $1)
		 ORDER BY first_name, last_name`, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Lookup{}
	for rows.Next() {
		var l Lookup
		if err := rows.Scan(&l.ID, &l.Name); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *Repository) Create(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, req CreateRequest) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO staff (
			branch_id, employee_code, first_name, last_name, gender,
			date_of_birth, date_of_joining, department_id, designation_id,
			qualification, phone, email, blood_group, address, city, state, pincode)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''),
		        NULLIF($6,'')::date, NULLIF($7,'')::date, $8, $9,
		        NULLIF($10,''), NULLIF($11,''), NULLIF($12,'')::citext,
		        NULLIF($13,''), NULLIF($14,''), NULLIF($15,''), NULLIF($16,''), NULLIF($17,''))
		RETURNING id`,
		branchID, req.EmployeeCode, req.FirstName, req.LastName, req.Gender,
		req.DateOfBirth, req.DateOfJoining, req.DepartmentID, req.DesignationID,
		req.Qualification, req.Phone, req.Email, req.BloodGroup, req.Address,
		req.City, req.State, req.Pincode,
	).Scan(&id)
	return id, err
}

// Update writes only the fields present in the request. A PATCH that omits
// `phone` must not blank an existing phone number, which is what a naive
// "SET everything" statement would do.
func (r *Repository) Update(ctx context.Context, tx pgx.Tx, id uuid.UUID, req UpdateRequest) error {
	set := []string{}
	args := []any{}

	add := func(col string, val any) {
		args = append(args, val)
		set = append(set, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	addDate := func(col string, val *string) {
		args = append(args, val)
		set = append(set, fmt.Sprintf("%s = NULLIF($%d,'')::date", col, len(args)))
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
		addDate("date_of_birth", req.DateOfBirth)
	}
	if req.DateOfJoining != nil {
		addDate("date_of_joining", req.DateOfJoining)
	}
	if req.DepartmentID != nil {
		add("department_id", *req.DepartmentID)
	}
	if req.DesignationID != nil {
		add("designation_id", *req.DesignationID)
	}
	if req.Qualification != nil {
		add("qualification", *req.Qualification)
	}
	if req.Phone != nil {
		add("phone", *req.Phone)
	}
	if req.Email != nil {
		args = append(args, *req.Email)
		set = append(set, fmt.Sprintf("email = NULLIF($%d,'')::citext", len(args)))
	}
	if req.BloodGroup != nil {
		add("blood_group", *req.BloodGroup)
	}
	if req.Address != nil {
		add("address", *req.Address)
	}
	if req.City != nil {
		add("city", *req.City)
	}
	if req.Status != nil {
		add("status", *req.Status)
	}

	if len(set) == 0 {
		return nil
	}
	set = append(set, "updated_at = now()")

	args = append(args, id)
	sql := fmt.Sprintf("UPDATE staff SET %s WHERE id = $%d", strings.Join(set, ", "), len(args))

	tag, err := tx.Exec(ctx, sql, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
