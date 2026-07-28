package imports

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ─── classes + sections ──────────────────────────────────────────────────────
//
// One row per SECTION, not per class. Schools naturally write their structure
// that way ("VIII, A, 40" / "VIII, B, 40"), and the importer upserts the class on
// first sight of its name.

type ClassImporter struct{}

func (ClassImporter) Entity() string { return "classes" }

func (ClassImporter) Columns() []Column {
	return []Column{
		{Name: "class", Required: true, Description: "Class name", Example: "VIII"},
		{Name: "level", Required: true, Description: "Numeric order; Nursery -2, LKG -1, UKG 0, I=1", Example: "8"},
		{Name: "section", Required: true, Description: "Section name", Example: "A"},
		{Name: "capacity", Description: "Maximum students", Example: "40"},
		{Name: "room", Description: "Room or block", Example: "Block B / 204"},
	}
}

func (ClassImporter) Validate(ctx context.Context, tx pgx.Tx, ic *Context, raw map[string]string) (map[string]any, []RowError) {
	var errs []RowError
	out := map[string]any{}

	out["class"] = Required(raw, "class", &errs)
	out["section"] = Required(raw, "section", &errs)
	if lvl, ok := ParseInt(raw, "level", true, &errs); ok {
		if lvl < -5 || lvl > 15 {
			errs = append(errs, RowError{Column: "level", Message: "must be between -5 and 15"})
		}
		out["level"] = lvl
	}
	if cap, ok := ParseInt(raw, "capacity", false, &errs); ok {
		if cap < 1 || cap > 200 {
			errs = append(errs, RowError{Column: "capacity", Message: "must be between 1 and 200"})
		} else {
			out["capacity"] = cap
		}
	}
	out["room"] = Optional(raw, "room")
	return out, errs
}

func (ClassImporter) Commit(ctx context.Context, tx pgx.Tx, ic *Context, n map[string]any) (uuid.UUID, string, error) {
	className := n["class"].(string)

	classID, cached := ic.Cached("class", className)
	if !cached {
		if err := tx.QueryRow(ctx, `
			INSERT INTO classes (branch_id, session_id, name, level)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (branch_id, session_id, name) DO UPDATE SET level = EXCLUDED.level
			RETURNING id`,
			ic.BranchID, ic.SessionID, className, n["level"],
		).Scan(&classID); err != nil {
			return uuid.Nil, "", err
		}
		ic.Cache("class", className, classID)
	}

	var capacity any
	if c, ok := n["capacity"]; ok {
		capacity = c
	}

	var sectionID uuid.UUID
	var inserted bool
	if err := tx.QueryRow(ctx, `
		INSERT INTO sections (class_id, name, capacity, room)
		VALUES ($1, $2, $3, NULLIF($4,''))
		ON CONFLICT (class_id, name)
		DO UPDATE SET capacity = EXCLUDED.capacity, room = EXCLUDED.room
		RETURNING id, (xmax = 0)`,
		classID, n["section"], capacity, n["room"],
	).Scan(&sectionID, &inserted); err != nil {
		return uuid.Nil, "", err
	}
	return sectionID, action(inserted), nil
}

// ─── staff ───────────────────────────────────────────────────────────────────

type StaffImporter struct{}

func (StaffImporter) Entity() string { return "staff" }

func (StaffImporter) Columns() []Column {
	return []Column{
		{Name: "employee_code", Required: true, Description: "Unique staff code", Example: "EMP001"},
		{Name: "first_name", Required: true, Description: "Given name", Example: "Rahul"},
		{Name: "last_name", Description: "Surname", Example: "Mehta"},
		{Name: "gender", Description: "male / female / other", Example: "male"},
		{Name: "date_of_birth", Description: "DD/MM/YYYY", Example: "12/05/1988"},
		{Name: "date_of_joining", Description: "DD/MM/YYYY", Example: "15/06/2021"},
		{Name: "phone", Description: "10-digit mobile", Example: "9876543210"},
		{Name: "email", Description: "Email address", Example: "rahul@school.example"},
		{Name: "designation", Description: "Created if it does not exist", Example: "PGT Mathematics"},
		{Name: "department", Description: "Created if it does not exist", Example: "Science"},
		{Name: "qualification", Description: "Highest qualification", Example: "M.Sc B.Ed"},
	}
}

func (StaffImporter) Validate(ctx context.Context, tx pgx.Tx, ic *Context, raw map[string]string) (map[string]any, []RowError) {
	var errs []RowError
	out := map[string]any{
		"employee_code":   Required(raw, "employee_code", &errs),
		"first_name":      Required(raw, "first_name", &errs),
		"last_name":       Optional(raw, "last_name"),
		"gender":          ParseEnum(raw, "gender", []string{"male", "female", "other"}, false, &errs),
		"date_of_birth":   ParseDate(raw, "date_of_birth", false, &errs),
		"date_of_joining": ParseDate(raw, "date_of_joining", false, &errs),
		"phone":           ParsePhone(raw, "phone", false, &errs),
		"email":           ParseEmail(raw, "email", &errs),
		"designation":     Optional(raw, "designation"),
		"department":      Optional(raw, "department"),
		"qualification":   Optional(raw, "qualification"),
	}
	return out, errs
}

func (StaffImporter) Commit(ctx context.Context, tx pgx.Tx, ic *Context, n map[string]any) (uuid.UUID, string, error) {
	deptID, err := lookupOrCreate(ctx, tx, ic, "department", "departments", n["department"].(string))
	if err != nil {
		return uuid.Nil, "", err
	}
	desigID, err := lookupOrCreate(ctx, tx, ic, "designation", "designations", n["designation"].(string))
	if err != nil {
		return uuid.Nil, "", err
	}

	var id uuid.UUID
	var inserted bool
	err = tx.QueryRow(ctx, `
		INSERT INTO staff (branch_id, employee_code, first_name, last_name, gender,
		                   date_of_birth, date_of_joining, phone, email,
		                   department_id, designation_id, qualification)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''), NULLIF($6,'')::date,
		        NULLIF($7,'')::date, NULLIF($8,''), NULLIF($9,'')::citext, $10, $11, NULLIF($12,''))
		ON CONFLICT (employee_code) DO UPDATE SET
			first_name = EXCLUDED.first_name, last_name = EXCLUDED.last_name,
			gender = EXCLUDED.gender, date_of_birth = EXCLUDED.date_of_birth,
			date_of_joining = EXCLUDED.date_of_joining, phone = EXCLUDED.phone,
			email = EXCLUDED.email, department_id = EXCLUDED.department_id,
			designation_id = EXCLUDED.designation_id, qualification = EXCLUDED.qualification,
			updated_at = now()
		RETURNING id, (xmax = 0)`,
		ic.BranchID, n["employee_code"], n["first_name"], n["last_name"], n["gender"],
		n["date_of_birth"], n["date_of_joining"], n["phone"], n["email"],
		deptID, desigID, n["qualification"],
	).Scan(&id, &inserted)
	if err != nil {
		return uuid.Nil, "", err
	}
	return id, action(inserted), nil
}

// ─── students ────────────────────────────────────────────────────────────────

type StudentImporter struct{}

func (StudentImporter) Entity() string { return "students" }

func (StudentImporter) Columns() []Column {
	return []Column{
		{Name: "admission_no", Required: true, Description: "Unique admission number", Example: "2026/001"},
		{Name: "first_name", Required: true, Description: "Given name", Example: "Aarav"},
		{Name: "last_name", Description: "Surname", Example: "Sharma"},
		{Name: "class", Required: true, Description: "Must already exist", Example: "VIII"},
		{Name: "section", Required: true, Description: "Must already exist in that class", Example: "A"},
		{Name: "roll_no", Description: "Unique within the section", Example: "1"},
		{Name: "gender", Description: "male / female / other", Example: "male"},
		{Name: "date_of_birth", Description: "DD/MM/YYYY", Example: "14/08/2012"},
		{Name: "admission_date", Description: "DD/MM/YYYY", Example: "01/04/2026"},
		{Name: "blood_group", Description: "Blood group", Example: "O+"},
		{Name: "category", Description: "General / OBC / SC / ST / EWS / RTE", Example: "General"},
		{Name: "religion", Description: "Religion", Example: "Hindu"},
		{Name: "apaar_id", Description: "12-digit APAAR ID", Example: "123456789012"},
		{Name: "phone", Description: "Student contact", Example: "9876500000"},
		{Name: "address", Description: "Residential address", Example: "12 Ratu Road"},
		{Name: "city", Description: "City", Example: "Ranchi"},
		{Name: "father_name", Description: "Creates a guardian record", Example: "Rakesh Sharma"},
		{Name: "father_phone", Description: "Primary contact for alerts", Example: "9812345670"},
		{Name: "mother_name", Description: "Creates a guardian record", Example: "Meera Sharma"},
		{Name: "mother_phone", Description: "Mother's mobile", Example: "9812345671"},
	}
}

func (StudentImporter) Validate(ctx context.Context, tx pgx.Tx, ic *Context, raw map[string]string) (map[string]any, []RowError) {
	var errs []RowError

	out := map[string]any{
		"admission_no":   Required(raw, "admission_no", &errs),
		"first_name":     Required(raw, "first_name", &errs),
		"last_name":      Optional(raw, "last_name"),
		"roll_no":        Optional(raw, "roll_no"),
		"gender":         ParseEnum(raw, "gender", []string{"male", "female", "other"}, false, &errs),
		"date_of_birth":  ParseDate(raw, "date_of_birth", false, &errs),
		"admission_date": ParseDate(raw, "admission_date", false, &errs),
		"blood_group":    Optional(raw, "blood_group"),
		"religion":       Optional(raw, "religion"),
		"phone":          ParsePhone(raw, "phone", false, &errs),
		"address":        Optional(raw, "address"),
		"city":           Optional(raw, "city"),
		"father_name":    Optional(raw, "father_name"),
		"father_phone":   ParsePhone(raw, "father_phone", false, &errs),
		"mother_name":    Optional(raw, "mother_name"),
		"mother_phone":   ParsePhone(raw, "mother_phone", false, &errs),
	}

	if apaar := Optional(raw, "apaar_id"); apaar != "" {
		if len(apaar) != 12 || strings.Trim(apaar, "0123456789") != "" {
			errs = append(errs, RowError{Column: "apaar_id", Message: "must be exactly 12 digits"})
		} else {
			out["apaar_id"] = apaar
		}
	}

	// Class and section are resolved during validation, not at commit, so
	// "class VIII-C does not exist" appears in the preview rather than failing
	// halfway through a 5,000-row write.
	className := Required(raw, "class", &errs)
	sectionName := Required(raw, "section", &errs)
	if className != "" && sectionName != "" {
		key := className + "|" + sectionName
		sectionID, ok := ic.Cached("section", key)
		if !ok {
			err := tx.QueryRow(ctx, `
				SELECT sec.id FROM sections sec
				  JOIN classes c ON c.id = sec.class_id
				 WHERE c.branch_id = $1 AND c.session_id = $2
				   AND lower(c.name) = lower($3) AND lower(sec.name) = lower($4)`,
				ic.BranchID, ic.SessionID, className, sectionName).Scan(&sectionID)
			if err != nil {
				errs = append(errs, RowError{Column: "class",
					Message: fmt.Sprintf("class %q section %q does not exist — import classes first",
						className, sectionName)})
			} else {
				ic.Cache("section", key, sectionID)
				ok = true
			}
		}
		if ok {
			out["section_id"] = sectionID
		}
	}

	if cat := Optional(raw, "category"); cat != "" {
		out["category"] = cat
	}
	return out, errs
}

func (StudentImporter) Commit(ctx context.Context, tx pgx.Tx, ic *Context, n map[string]any) (uuid.UUID, string, error) {
	var categoryID any
	if c, ok := n["category"].(string); ok && c != "" {
		id, err := lookupOrCreate(ctx, tx, ic, "category", "student_categories", c)
		if err != nil {
			return uuid.Nil, "", err
		}
		categoryID = id
	}
	var apaar any
	if a, ok := n["apaar_id"]; ok {
		apaar = a
	}

	var studentID uuid.UUID
	var inserted bool
	if err := tx.QueryRow(ctx, `
		INSERT INTO students (branch_id, admission_no, admission_date, first_name, last_name,
		                      gender, date_of_birth, blood_group, religion, apaar_id,
		                      phone, address, city, category_id)
		VALUES ($1, $2, COALESCE(NULLIF($3,'')::date, current_date), $4, NULLIF($5,''),
		        NULLIF($6,''), NULLIF($7,'')::date, NULLIF($8,''), NULLIF($9,''), $10,
		        NULLIF($11,''), NULLIF($12,''), NULLIF($13,''), $14)
		ON CONFLICT (admission_no) DO UPDATE SET
			first_name = EXCLUDED.first_name, last_name = EXCLUDED.last_name,
			gender = EXCLUDED.gender, date_of_birth = EXCLUDED.date_of_birth,
			blood_group = EXCLUDED.blood_group, religion = EXCLUDED.religion,
			apaar_id = EXCLUDED.apaar_id, phone = EXCLUDED.phone,
			address = EXCLUDED.address, city = EXCLUDED.city,
			category_id = EXCLUDED.category_id, updated_at = now()
		RETURNING id, (xmax = 0)`,
		ic.BranchID, n["admission_no"], n["admission_date"], n["first_name"], n["last_name"],
		n["gender"], n["date_of_birth"], n["blood_group"], n["religion"], apaar,
		n["phone"], n["address"], n["city"], categoryID,
	).Scan(&studentID, &inserted); err != nil {
		return uuid.Nil, "", err
	}

	sectionID := n["section_id"].(uuid.UUID)
	var classID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT class_id FROM sections WHERE id = $1`, sectionID).Scan(&classID); err != nil {
		return uuid.Nil, "", err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO student_enrollments (student_id, session_id, class_id, section_id, roll_no)
		VALUES ($1, $2, $3, $4, NULLIF($5,''))
		ON CONFLICT (student_id, session_id) DO UPDATE SET
			class_id = EXCLUDED.class_id, section_id = EXCLUDED.section_id,
			roll_no = EXCLUDED.roll_no, updated_at = now()`,
		studentID, ic.SessionID, classID, sectionID, n["roll_no"]); err != nil {
		return uuid.Nil, "", err
	}

	// Guardians are matched on (student, relation) so a re-upload corrects a
	// phone number instead of adding a second father.
	for _, g := range []struct{ rel, name, phone string }{
		{"father", n["father_name"].(string), n["father_phone"].(string)},
		{"mother", n["mother_name"].(string), n["mother_phone"].(string)},
	} {
		if g.name == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO guardians (student_id, relation, name, phone, is_primary)
			SELECT $1, $2, $3, NULLIF($4,''), $5
			WHERE NOT EXISTS (SELECT 1 FROM guardians WHERE student_id = $1 AND relation = $2)`,
			studentID, g.rel, g.name, g.phone, g.rel == "father"); err != nil {
			return uuid.Nil, "", err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE guardians SET name = $3, phone = COALESCE(NULLIF($4,''), phone), updated_at = now()
			 WHERE student_id = $1 AND relation = $2`,
			studentID, g.rel, g.name, g.phone); err != nil {
			return uuid.Nil, "", err
		}
	}

	return studentID, action(inserted), nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

// lookupOrCreate resolves a free-text name to an id, creating the row if needed.
// Schools type departments and designations directly into the spreadsheet; making
// them pre-register every value would make the first import impossible.
func lookupOrCreate(ctx context.Context, tx pgx.Tx, ic *Context, bucket, table, name string) (any, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	if id, ok := ic.Cached(bucket, name); ok {
		return id, nil
	}

	var id uuid.UUID
	err := tx.QueryRow(ctx,
		fmt.Sprintf(`INSERT INTO %s (name) VALUES ($1)
		             ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name
		             RETURNING id`, table), name).Scan(&id)
	if err != nil {
		return nil, err
	}
	ic.Cache(bucket, name, id)
	return id, nil
}

// xmax = 0 is true only for a freshly inserted row, so an upsert can report
// whether it created or updated without a prior SELECT.
func action(inserted bool) string {
	if inserted {
		return "created"
	}
	return "updated"
}
