-- Bulk import engine.
--
-- Generic on purpose: one job/row pair serves every entity. Each module registers
-- an importer that knows its columns and validation; the machinery around it —
-- upload, parse, validate, preview, commit, error report — is written once here.
--
-- Flow: upload file → job(dry_run) → worker parses into import_rows → validate
-- each row → user reviews counts + errors → job(commit) → worker writes the
-- valid rows → annotated error file for whatever failed.

CREATE TABLE IF NOT EXISTS import_jobs (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    branch_id  uuid        NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
    session_id uuid REFERENCES academic_sessions(id) ON DELETE SET NULL,

    -- Which importer handles this file. Validated against the registry at upload
    -- so an unknown entity fails immediately rather than inside a worker.
    entity     text        NOT NULL
               CHECK (entity IN ('classes', 'sections', 'subjects', 'staff',
                                 'students', 'guardians')),

    -- dry_run validates and reports without writing. commit writes.
    -- A job is created as dry_run and promoted; it never starts at commit, so a
    -- file is always seen before it lands.
    mode       text        NOT NULL DEFAULT 'dry_run'
               CHECK (mode IN ('dry_run', 'commit')),

    -- strict aborts the whole import if any row is invalid. Safe by default
    -- because rows upsert on their natural key, so fixing and re-uploading is
    -- cheap and cannot duplicate.
    on_error   text        NOT NULL DEFAULT 'strict'
               CHECK (on_error IN ('strict', 'skip')),

    status     text        NOT NULL DEFAULT 'pending'
               CHECK (status IN ('pending', 'parsing', 'validating', 'validated',
                                 'importing', 'completed', 'failed', 'cancelled')),

    file_key          text NOT NULL,              -- object-storage key of the upload
    original_filename text NOT NULL,
    error_file_key    text,                       -- annotated copy, generated on failure

    total_rows    int NOT NULL DEFAULT 0,
    valid_rows    int NOT NULL DEFAULT 0,
    invalid_rows  int NOT NULL DEFAULT 0,
    imported_rows int NOT NULL DEFAULT 0,

    -- Failure reason when the job itself dies (unreadable file, missing columns)
    -- as opposed to individual rows failing validation.
    failure_reason text,
    summary        jsonb NOT NULL DEFAULT '{}'::jsonb,

    created_by  uuid        NOT NULL,             -- control.users.id
    created_at  timestamptz NOT NULL DEFAULT now(),
    started_at  timestamptz,
    finished_at timestamptz
);

CREATE INDEX IF NOT EXISTS import_jobs_branch_idx ON import_jobs (branch_id, created_at DESC);
CREATE INDEX IF NOT EXISTS import_jobs_status_idx ON import_jobs (status)
    WHERE status IN ('pending', 'parsing', 'validating', 'importing');

-- One row per spreadsheet row. Staging the parse means validation, the error
-- report and the commit all read from here instead of re-parsing the file, and a
-- job that dies mid-commit can be resumed rather than restarted.
CREATE TABLE IF NOT EXISTS import_rows (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id     uuid        NOT NULL REFERENCES import_jobs(id) ON DELETE CASCADE,

    -- 1-based spreadsheet row number including the header, so error messages
    -- point at the line the user sees in Excel.
    row_number int         NOT NULL,

    raw        jsonb       NOT NULL,              -- exactly as read from the file
    normalized jsonb,                             -- after trimming, date parsing, FK resolution

    status     text        NOT NULL DEFAULT 'pending'
               CHECK (status IN ('pending', 'valid', 'invalid', 'imported', 'skipped')),

    -- [{"column":"date_of_birth","message":"not a valid date: 31/02/2015"}]
    errors     jsonb       NOT NULL DEFAULT '[]'::jsonb,

    -- Set on commit: which record this row created or updated.
    entity_id  uuid,
    action     text CHECK (action IN ('created', 'updated')),

    CONSTRAINT import_rows_uniq UNIQUE (job_id, row_number)
);

CREATE INDEX IF NOT EXISTS import_rows_job_status_idx ON import_rows (job_id, status);
-- Fetching just the failures to build the annotated error file is the hot query
-- on a 10,000-row import.
CREATE INDEX IF NOT EXISTS import_rows_invalid_idx ON import_rows (job_id, row_number)
    WHERE status = 'invalid';
