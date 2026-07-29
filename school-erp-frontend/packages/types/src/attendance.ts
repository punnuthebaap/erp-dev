import type { UUID } from './api';

/**
 * The register. Mirrors internal/modules/attendance.
 *
 * `period` is 0 in daily mode and 1..n in period mode, which is why it is part
 * of every request rather than an optional extra: a school can switch modes
 * mid-session and old rows keep the period they were written with.
 */

export type AttendanceStatus = 'present' | 'absent' | 'late' | 'half_day' | 'leave' | 'excused';

export type StaffAttendanceStatus =
  'present' | 'absent' | 'late' | 'half_day' | 'leave' | 'on_duty' | 'holiday';

export type AttendanceMode = 'daily' | 'period';

/**
 * `status: null` means not marked yet, which is a different fact from 'absent'.
 * Collapsing the two is how a school ends up reporting a whole section absent on
 * a day nobody opened the app.
 */
export interface RosterEntry {
  enrollment_id: UUID;
  student_id: UUID;
  admission_no: string;
  name: string;
  roll_no: string | null;
  photo_key: string | null;
  status: AttendanceStatus | null;
  remarks: string | null;
  marked_at: string | null;
}

export interface Roster {
  date: string;
  section_id: UUID;
  class_name: string;
  section_name: string;
  period: number;
  mode: AttendanceMode;
  /** A holiday or weekly off. The roster is still returned; the UI warns. */
  is_closed: boolean;
  closed_for: string | null;
  total: number;
  marked: number;
  students: RosterEntry[];
}

export interface MarkEntry {
  enrollment_id: UUID;
  status: AttendanceStatus;
  remarks?: string;
}

export interface MarkRequest {
  section_id: UUID;
  date: string;
  period?: number;
  subject_id?: UUID;
  source?: 'web' | 'mobile';
  entries: MarkEntry[];
}

export interface MarkResult {
  date: string;
  period: number;
  marked: number;
  absent: number;
  /** Entries naming an enrolment not in this section; dropped, not fatal. */
  skipped: number;
}

export interface StudentSummary {
  student_id: UUID;
  name: string;
  roll_no: string | null;
  present: number;
  absent: number;
  late: number;
  leave: number;
  working_days: number;
  percentage: number;
}

export interface SectionSummary {
  section_id: UUID;
  class_name: string;
  section_name: string;
  from: string;
  to: string;
  working_days: number;
  students: StudentSummary[];
}

export interface DayMark {
  date: string;
  period: number;
  status: AttendanceStatus;
  subject: string | null;
  remarks: string | null;
}

export interface StudentAttendance {
  student_id: UUID;
  name: string;
  from: string;
  to: string;
  present: number;
  absent: number;
  late: number;
  leave: number;
  working_days: number;
  percentage: number;
  days: DayMark[];
}

export interface StaffAttendanceEntry {
  staff_id: UUID;
  employee_code: string;
  name: string;
  designation: string | null;
  status: StaffAttendanceStatus | null;
  check_in: string | null;
  check_out: string | null;
  remarks: string | null;
}

export interface StaffRoster {
  date: string;
  total: number;
  marked: number;
  staff: StaffAttendanceEntry[];
}

export interface StaffMarkRequest {
  date: string;
  entries: Array<{
    staff_id: UUID;
    status: StaffAttendanceStatus;
    check_in?: string;
    check_out?: string;
    remarks?: string;
  }>;
}

// ─── calendar ────────────────────────────────────────────────────────────────

export interface AttendanceSettings {
  branch_id: UUID;
  /** 0 = Sunday. */
  weekly_offs: number[];
  mode: AttendanceMode;
  periods_per_day: number;
  notify_absent: boolean;
  notify_after: string;
}

export type HolidayType = 'holiday' | 'weekly_off' | 'exam' | 'event' | 'vacation';

export interface Holiday {
  id: UUID;
  branch_id: UUID;
  date: string;
  name: string;
  type: HolidayType;
  /** An 'event' day still expects attendance. */
  is_working: boolean;
}

export interface HolidayRequest {
  date: string;
  name: string;
  type?: HolidayType;
  is_working?: boolean;
  branch_id?: UUID;
}

/** Ordered worst-first, matching the server's severity roll-up. */
export const ATTENDANCE_STATUSES: ReadonlyArray<{
  value: AttendanceStatus;
  label: string;
  short: string;
}> = [
  { value: 'present', label: 'Present', short: 'P' },
  { value: 'absent', label: 'Absent', short: 'A' },
  { value: 'late', label: 'Late', short: 'L' },
  { value: 'half_day', label: 'Half day', short: 'H' },
  { value: 'leave', label: 'Leave', short: 'Lv' },
  { value: 'excused', label: 'Excused', short: 'E' },
];
