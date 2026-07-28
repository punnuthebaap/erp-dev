// Package imports is the generic bulk-import engine.
//
// Every entity needs the same machinery — upload, parse, validate, preview,
// commit, error report — and only the column mapping and validation differ. That
// difference is the Importer interface; everything else is written once here.
//
// Flow: upload → dry-run job → rows staged and validated → user reviews counts
// and errors → commit → valid rows written.
package imports

import (
	"time"

	"github.com/google/uuid"
)

// MaxRows caps a single import.
//
// Processing currently happens inside the HTTP request, so this is what stops a
// 200k-row paste from holding a connection open for minutes. When execution moves
// to the Asynq worker (see service.go) the cap can rise substantially; the job
// and row tables already model the async states.
const MaxRows = 5000

type Job struct {
	ID        uuid.UUID  `json:"id"`
	BranchID  uuid.UUID  `json:"branch_id"`
	SessionID *uuid.UUID `json:"session_id"`
	Entity    string     `json:"entity"`
	Mode      string     `json:"mode"`
	OnError   string     `json:"on_error"`
	Status    string     `json:"status"`

	OriginalFilename string `json:"original_filename"`

	TotalRows    int `json:"total_rows"`
	ValidRows    int `json:"valid_rows"`
	InvalidRows  int `json:"invalid_rows"`
	ImportedRows int `json:"imported_rows"`

	FailureReason *string    `json:"failure_reason"`
	CreatedBy     uuid.UUID  `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}

type Row struct {
	ID        uuid.UUID         `json:"id"`
	RowNumber int               `json:"row_number"`
	Raw       map[string]string `json:"raw"`
	Status    string            `json:"status"`
	Errors    []RowError        `json:"errors"`
	EntityID  *uuid.UUID        `json:"entity_id"`
	Action    *string           `json:"action"`
}

// RowError points at a specific cell so the UI can highlight it and the
// annotated CSV can name the column the user has to fix.
type RowError struct {
	Column  string `json:"column"`
	Message string `json:"message"`
}

// Column describes one spreadsheet column for validation and for the downloadable
// template. Example is what appears in the template's sample row — schools follow
// examples far more reliably than instructions.
type Column struct {
	Name        string `json:"name"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
	Example     string `json:"example"`
}

type UploadResponse struct {
	Job  Job   `json:"job"`
	Rows []Row `json:"invalid_rows,omitempty"`
}
