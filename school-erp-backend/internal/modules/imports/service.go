package imports

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

type Service struct {
	repo     *Repository
	registry *Registry
}

func NewService(r *Repository, reg *Registry) *Service {
	return &Service{repo: r, registry: reg}
}

func (s *Service) Registry() *Registry { return s.registry }

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, httpx.NewError(http.StatusConflict, "no_active_session",
			"No academic session is active. Create one before importing.")
	}
	return id, err
}

func (s *Service) branch(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) (uuid.UUID, error) {
	if scoped := httpx.BranchFilter(actor, "import.execute"); scoped != nil {
		return *scoped, nil
	}
	// School-wide user: default to the primary branch rather than refusing.
	// An import is always "into a campus", and the primary is the only sensible
	// default when the caller has not said otherwise.
	var id uuid.UUID
	err := tx.QueryRow(ctx,
		`SELECT id FROM branches WHERE is_active ORDER BY is_primary DESC, created_at LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, httpx.Invalid("This school has no active branch", nil)
	}
	return id, err
}

// Upload parses, stages and validates a file. It never writes entity data — the
// job is created in dry_run and stays there until Commit is called explicitly.
//
// NOTE: this runs inside the HTTP request rather than on the Asynq worker, which
// is why MaxRows exists. The job/row tables already model the async states, so
// moving execution to the worker is a change of call site, not of schema or API.
func (s *Service) Upload(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, entity, filename, onError string, file io.Reader, branchOverride *uuid.UUID) (*UploadResponse, error) {
	importer, ok := s.registry.Get(entity)
	if !ok {
		return nil, httpx.Invalid("Unknown import type: "+entity,
			map[string]string{"entity": "unknown"})
	}
	if onError != "skip" {
		onError = "strict"
	}

	branchID, err := s.branch(ctx, tx, actor)
	if err != nil {
		return nil, err
	}
	if branchOverride != nil && httpx.BranchFilter(actor, "import.execute") == nil {
		branchID = *branchOverride
	}
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	parsed, err := Parse(filename, file)
	if err != nil {
		switch {
		case errors.Is(err, ErrUnsupportedFT), errors.Is(err, ErrEmptyFile),
			errors.Is(err, ErrNoHeader), errors.Is(err, ErrTooManyRows):
			return nil, httpx.Invalid(err.Error(), nil)
		}
		return nil, httpx.Invalid("Could not read the file: "+err.Error(), nil)
	}

	job, err := s.repo.CreateJob(ctx, tx, branchID, sessionID, actor.UserID, entity, filename, onError)
	if err != nil {
		return nil, err
	}

	ic := NewContext(branchID, sessionID)
	staged := make([]stagedRow, 0, len(parsed))
	seen := map[string]int{}
	valid, invalid := 0, 0

	for _, p := range parsed {
		_, errs := importer.Validate(ctx, tx, ic, p.Values)

		// Duplicates *within the file* are invisible to a database unique index
		// until the second row hits it, halfway through the commit. Catching them
		// during validation means the whole conflict shows up in the preview.
		if key := naturalKey(entity, p.Values); key != "" {
			if first, dup := seen[key]; dup {
				errs = append(errs, RowError{
					Column:  naturalKeyColumn(entity),
					Message: "duplicate of row " + strconv.Itoa(first) + " in this file",
				})
			} else {
				seen[key] = p.Number
			}
		}

		status := "valid"
		if len(errs) > 0 {
			status = "invalid"
			invalid++
		} else {
			valid++
		}
		staged = append(staged, stagedRow{Number: p.Number, Raw: p.Values, Status: status, Errors: errs})
	}

	if err := s.repo.InsertRows(ctx, tx, job.ID, staged); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateCounts(ctx, tx, job.ID, "validated", len(parsed), valid, invalid, 0); err != nil {
		return nil, err
	}

	job.Status = "validated"
	job.TotalRows, job.ValidRows, job.InvalidRows = len(parsed), valid, invalid

	// Return the first invalid rows inline so the UI can show what is wrong
	// without a second request. The full set is paginated at /rows.
	bad, err := s.repo.ListRows(ctx, tx, job.ID, "invalid", 20)
	if err != nil {
		return nil, err
	}
	return &UploadResponse{Job: *job, Rows: bad}, nil
}

// Commit writes the valid rows of a validated job.
func (s *Service) Commit(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, jobID uuid.UUID) (*Job, error) {
	job, err := s.repo.GetJob(ctx, tx, jobID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if scoped := httpx.BranchFilter(actor, "import.execute"); scoped != nil && *scoped != job.BranchID {
		return nil, httpx.ErrNotFound
	}

	switch job.Status {
	case "validated":
	case "completed":
		return nil, httpx.NewError(http.StatusConflict, "already_committed",
			"This import has already been committed")
	default:
		return nil, httpx.NewError(http.StatusConflict, "not_validated",
			"This import is not ready to commit (status: "+job.Status+")")
	}

	// strict is the default because rows upsert on their natural key: fixing the
	// file and re-uploading is cheap and cannot duplicate anything.
	if job.OnError == "strict" && job.InvalidRows > 0 {
		return nil, httpx.NewError(http.StatusConflict, "invalid_rows",
			"This file has rows with errors. Fix them and upload again, or re-upload with on_error=skip.")
	}

	importer, ok := s.registry.Get(job.Entity)
	if !ok {
		return nil, httpx.Invalid("Unknown import type: "+job.Entity, nil)
	}

	rows, err := s.repo.ListRows(ctx, tx, jobID, "valid", MaxRows)
	if err != nil {
		return nil, err
	}

	sessionID := job.SessionID
	if sessionID == nil {
		sid, err := activeSession(ctx, tx)
		if err != nil {
			return nil, err
		}
		sessionID = &sid
	}
	ic := NewContext(job.BranchID, *sessionID)

	imported := 0
	for _, row := range rows {
		norm, errs := importer.Validate(ctx, tx, ic, row.Raw)
		if len(errs) > 0 {
			// The world changed between validation and commit — a class was
			// renamed, say. Mark the row rather than aborting the whole import.
			if err := s.repo.MarkRow(ctx, tx, jobID, row.RowNumber, "invalid", nil, nil, errs); err != nil {
				return nil, err
			}
			continue
		}

		id, act, err := importer.Commit(ctx, tx, ic, norm)
		if err != nil {
			// A write failure aborts everything: the request transaction rolls
			// back, so a partially imported roll cannot be left behind.
			return nil, httpx.NewError(http.StatusUnprocessableEntity, "import_failed",
				"Row "+strconv.Itoa(row.RowNumber)+" could not be imported: "+err.Error())
		}
		imported++
		a := act
		// Not ignored: a failed UPDATE inside the transaction poisons it, and the
		// next row then fails with an opaque "transaction is aborted" instead of
		// the real cause.
		if err := s.repo.MarkRow(ctx, tx, jobID, row.RowNumber, "imported", &id, &a, nil); err != nil {
			return nil, err
		}
	}

	if err := s.repo.UpdateCounts(ctx, tx, jobID, "completed",
		job.TotalRows, job.ValidRows, job.InvalidRows, imported); err != nil {
		return nil, err
	}
	if err := s.repo.SetMode(ctx, tx, jobID, "commit", "completed"); err != nil {
		return nil, err
	}
	return s.repo.GetJob(ctx, tx, jobID)
}

func (s *Service) GetJob(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Job, error) {
	job, err := s.repo.GetJob(ctx, tx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if scoped := httpx.BranchFilter(actor, "import.read"); scoped != nil && *scoped != job.BranchID {
		return nil, httpx.ErrNotFound
	}
	return job, nil
}

func (s *Service) ListJobs(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) ([]Job, error) {
	return s.repo.ListJobs(ctx, tx, httpx.BranchFilter(actor, "import.read"))
}

func (s *Service) ListRows(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, jobID uuid.UUID, status string, limit int) ([]Row, error) {
	if _, err := s.GetJob(ctx, tx, actor, jobID); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 500 {
		limit = 100
	}
	return s.repo.ListRows(ctx, tx, jobID, status, limit)
}

// naturalKey is the column an entity upserts on, used to catch duplicates inside
// a single file before the database sees them.
func naturalKey(entity string, raw map[string]string) string {
	switch entity {
	case "students":
		return raw["admission_no"]
	case "staff":
		return raw["employee_code"]
	case "classes":
		return raw["class"] + "|" + raw["section"]
	}
	return ""
}

func naturalKeyColumn(entity string) string {
	switch entity {
	case "students":
		return "admission_no"
	case "staff":
		return "employee_code"
	case "classes":
		return "section"
	}
	return ""
}
