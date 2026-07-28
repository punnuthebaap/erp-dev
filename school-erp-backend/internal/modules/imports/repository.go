package imports

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("import job not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

const jobCols = `
	id, branch_id, session_id, entity, mode, on_error, status, original_filename,
	total_rows, valid_rows, invalid_rows, imported_rows, failure_reason,
	created_by, created_at, finished_at`

func scanJob(row pgx.Row) (*Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.BranchID, &j.SessionID, &j.Entity, &j.Mode, &j.OnError,
		&j.Status, &j.OriginalFilename, &j.TotalRows, &j.ValidRows, &j.InvalidRows,
		&j.ImportedRows, &j.FailureReason, &j.CreatedBy, &j.CreatedAt, &j.FinishedAt)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (r *Repository) CreateJob(ctx context.Context, tx pgx.Tx, branchID, sessionID, createdBy uuid.UUID, entity, filename, onError string) (*Job, error) {
	return scanJob(tx.QueryRow(ctx, `
		INSERT INTO import_jobs (branch_id, session_id, entity, mode, on_error,
		                         status, file_key, original_filename, created_by, started_at)
		VALUES ($1, $2, $3, 'dry_run', $4, 'validating', '', $5, $6, now())
		RETURNING `+jobCols,
		branchID, sessionID, entity, onError, filename, createdBy))
}

func (r *Repository) GetJob(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Job, error) {
	j, err := scanJob(tx.QueryRow(ctx, `SELECT `+jobCols+` FROM import_jobs WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (r *Repository) ListJobs(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID) ([]Job, error) {
	rows, err := tx.Query(ctx, `SELECT `+jobCols+`
		  FROM import_jobs
		 WHERE ($1::uuid IS NULL OR branch_id = $1)
		 ORDER BY created_at DESC LIMIT 50`, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

// InsertRows stages the whole file in one round trip. Row-by-row inserts on a
// 5,000-row import would dominate the request.
func (r *Repository) InsertRows(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, rows []stagedRow) error {
	if len(rows) == 0 {
		return nil
	}
	src := make([][]any, 0, len(rows))
	for _, row := range rows {
		rawJSON, err := json.Marshal(row.Raw)
		if err != nil {
			return err
		}
		errJSON, err := json.Marshal(row.Errors)
		if err != nil {
			return err
		}
		src = append(src, []any{jobID, row.Number, rawJSON, row.Status, errJSON})
	}
	_, err := tx.CopyFrom(ctx,
		pgx.Identifier{"import_rows"},
		[]string{"job_id", "row_number", "raw", "status", "errors"},
		pgx.CopyFromRows(src))
	return err
}

type stagedRow struct {
	Number int
	Raw    map[string]string
	Status string
	Errors []RowError
}

func (r *Repository) UpdateCounts(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, status string, total, valid, invalid, imported int) error {
	_, err := tx.Exec(ctx, `
		UPDATE import_jobs
		   SET status = $2, total_rows = $3, valid_rows = $4, invalid_rows = $5,
		       imported_rows = $6,
		       finished_at = CASE WHEN $2 IN ('validated','completed','failed') THEN now() ELSE finished_at END
		 WHERE id = $1`, jobID, status, total, valid, invalid, imported)
	return err
}

func (r *Repository) FailJob(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, reason string) error {
	_, err := tx.Exec(ctx, `
		UPDATE import_jobs SET status = 'failed', failure_reason = $2, finished_at = now()
		 WHERE id = $1`, jobID, reason)
	return err
}

func (r *Repository) SetMode(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, mode, status string) error {
	_, err := tx.Exec(ctx,
		`UPDATE import_jobs SET mode = $2, status = $3 WHERE id = $1`, jobID, mode, status)
	return err
}

func (r *Repository) ListRows(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, status string, limit int) ([]Row, error) {
	sql := `SELECT id, row_number, raw, status, errors, entity_id, action
	          FROM import_rows WHERE job_id = $1`
	args := []any{jobID}
	if status != "" {
		args = append(args, status)
		sql += ` AND status = $2`
	}
	args = append(args, limit)
	sql += ` ORDER BY row_number LIMIT $` + strconv.Itoa(len(args))

	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Row{}
	for rows.Next() {
		var r Row
		var raw, errs []byte
		if err := rows.Scan(&r.ID, &r.RowNumber, &raw, &r.Status, &errs, &r.EntityID, &r.Action); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Raw)
		_ = json.Unmarshal(errs, &r.Errors)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (r *Repository) MarkRow(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, rowNumber int, status string, entityID *uuid.UUID, act *string, errs []RowError) error {
	if errs == nil {
		// json.Marshal(nil slice) is "null", which satisfies jsonb but reads
		// badly; an empty list is what "no errors" means here.
		errs = []RowError{}
	}
	errJSON, err := json.Marshal(errs)
	if err != nil {
		return err
	}

	// string(...), not the raw []byte. Under QueryExecModeExec there is no
	// statement description, so pgx cannot tell that this parameter is destined
	// for a jsonb column and encodes a []byte as bytea — Postgres then receives
	// "\x5b5d" and rejects it with "invalid input syntax for type json".
	_, err = tx.Exec(ctx, `
		UPDATE import_rows SET status = $3, entity_id = $4, action = $5, errors = $6::jsonb
		 WHERE job_id = $1 AND row_number = $2`,
		jobID, rowNumber, status, entityID, act, string(errJSON))
	return err
}
