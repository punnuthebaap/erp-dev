import type { Timestamp, UUID } from './api';

export type ImportEntity = 'classes' | 'sections' | 'subjects' | 'staff' | 'students' | 'guardians';

/**
 * A job is created as dry_run and promoted to commit. There is no way to write
 * without previewing first — schools send messy spreadsheets.
 */
export type ImportMode = 'dry_run' | 'commit';

/**
 * strict refuses to commit a file containing any invalid row. Safe as a default
 * because every importer upserts on its natural key, so fixing the file and
 * re-uploading cannot duplicate anything.
 */
export type ImportOnError = 'strict' | 'skip';

export type ImportStatus =
  | 'pending'
  | 'parsing'
  | 'validating'
  | 'validated'
  | 'importing'
  | 'completed'
  | 'failed'
  | 'cancelled';

export type ImportRowStatus = 'pending' | 'valid' | 'invalid' | 'imported' | 'skipped';

export interface ImportJob {
  id: UUID;
  branch_id: UUID;
  session_id: UUID | null;
  entity: ImportEntity;
  mode: ImportMode;
  on_error: ImportOnError;
  status: ImportStatus;
  original_filename: string;
  total_rows: number;
  valid_rows: number;
  invalid_rows: number;
  imported_rows: number;
  failure_reason: string | null;
  created_by: UUID;
  created_at: Timestamp;
  finished_at: Timestamp | null;
}

/** Points at a specific cell so the UI can highlight the column to fix. */
export interface ImportRowError {
  column: string;
  message: string;
}

export interface ImportRow {
  id: UUID;
  /** 1-based spreadsheet line, header included — matches what Excel shows. */
  row_number: number;
  raw: Record<string, string>;
  status: ImportRowStatus;
  errors: ImportRowError[];
  entity_id: UUID | null;
  action: 'created' | 'updated' | null;
}

export interface ImportUploadResponse {
  job: ImportJob;
  /** First few failures, inline, so the preview needs no second request. */
  invalid_rows?: ImportRow[];
}

/** Order matters: students reference classes, so classes must be imported first. */
export const IMPORT_SEQUENCE: readonly {
  entity: ImportEntity;
  label: string;
  hint: string;
}[] = [
  {
    entity: 'classes',
    label: 'Classes & sections',
    hint: 'Import these first — students reference them by name',
  },
  {
    entity: 'staff',
    label: 'Staff',
    hint: 'Teachers must exist before they can be assigned to a section',
  },
  {
    entity: 'students',
    label: 'Students & guardians',
    hint: 'Requires classes and sections to already exist',
  },
];
