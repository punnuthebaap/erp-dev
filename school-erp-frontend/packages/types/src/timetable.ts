import type { Timestamp, UUID } from './api';

/**
 * The timetable.
 *
 * The shape of a school day is configuration, not code: how many periods, how
 * long, what the breaks are called, and which weekdays the school works. None of
 * it is an enum here for the same reason none of it is one in the database.
 */

/** ISO-8601: 1 = Monday … 7 = Sunday, matching Postgres EXTRACT(ISODOW). */
export type Weekday = 1 | 2 | 3 | 4 | 5 | 6 | 7;

export const WEEKDAY_NAMES: Record<Weekday, string> = {
  1: 'Monday',
  2: 'Tuesday',
  3: 'Wednesday',
  4: 'Thursday',
  5: 'Friday',
  6: 'Saturday',
  7: 'Sunday',
};

/**
 * A closed union, unlike most lists in this codebase: the backend branches on
 * `teaching` (nothing can be scheduled into a break), so this is structure
 * rather than per-school configuration. The *names* — "Lunch", "Assembly" — are
 * free text a school chooses.
 */
export type PeriodKind = 'teaching' | 'break' | 'assembly' | 'activity';

export interface BellSchedule {
  id: UUID;
  branch_id: UUID;
  session_id: UUID;
  name: string;
  is_default: boolean;
  periods?: BellPeriod[];
  /** Which weekdays run this schedule. */
  days?: number[];
  created_at: Timestamp;
}

export interface BellPeriod {
  id: UUID;
  schedule_id: UUID;
  sequence: number;
  name: string;
  /** "08:40" — minutes, never seconds. */
  starts_at: string;
  ends_at: string;
  kind: PeriodKind;
}

export interface WorkingDay {
  day_of_week: number;
  day_name: string;
  schedule_id: UUID;
  schedule_name: string;
}

export interface TimetableSlot {
  id: UUID;
  branch_id: UUID;
  session_id: UUID;
  section_id: UUID;
  class_name?: string;
  section_name?: string;
  day_of_week: number;
  period_id: UUID;
  period_name?: string;
  period_sequence?: number;
  starts_at?: string;
  ends_at?: string;
  subject_id: UUID;
  subject_code?: string;
  subject_name?: string;
  teacher_id?: UUID;
  teacher_name?: string;
  room?: string;
}

/**
 * A timetable as a wall chart, pivoted server-side.
 *
 * Assembled on the server because every client would otherwise reimplement the
 * same pivot and they would disagree about what an empty cell means — a free
 * period and a break look identical in a list of slots and are entirely
 * different on a chart.
 */
export interface TimetableGrid {
  title: string;
  days: WorkingDay[];
  rows: TimetableGridRow[];
}

export interface TimetableGridRow {
  period: BellPeriod;
  /** Indexed to match `days`. Null is a free period, not a break. */
  cells: (TimetableSlot | null)[];
}

export interface TeacherLoad {
  teacher_id: UUID;
  teacher_name: string;
  periods: number;
  free_periods: number;
}

// ─── requests ────────────────────────────────────────────────────────────────

export interface BellScheduleRequest {
  branch_id?: UUID;
  session_id?: UUID;
  name: string;
  is_default?: boolean;
  periods: BellPeriodRequest[];
}

export interface BellPeriodRequest {
  sequence: number;
  name: string;
  starts_at: string;
  ends_at: string;
  kind?: PeriodKind;
}

export interface WorkingDayRequest {
  day_of_week: number;
  /** Omit to clear the day — that is how a school drops Saturday. */
  schedule_id?: UUID;
  branch_id?: UUID;
  session_id?: UUID;
}

export interface TimetableSlotRequest {
  section_id: UUID;
  day_of_week: number;
  period_id: UUID;
  subject_id: UUID;
  teacher_id?: UUID;
  room?: string;
}
