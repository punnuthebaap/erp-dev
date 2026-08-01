/**
 * Mirrors control.permissions. Each module's migration appends codes here in the
 * same commit — a permission that exists in SQL but not in this union means the
 * UI cannot gate on it, which is how "everyone sees the fees tab" bugs happen.
 */
export type PermissionCode =
  // R0 — platform
  | 'tenant.read'
  | 'tenant.manage'
  | 'user.read'
  | 'user.manage'
  | 'role.read'
  | 'role.manage'
  | 'settings.read'
  | 'settings.manage'
  | 'audit.read'
  // R1 — academic core
  | 'session.read'
  | 'session.manage'
  | 'academics.read'
  | 'academics.manage'
  | 'academics.promote'
  | 'student.read'
  | 'student.manage'
  | 'student.delete'
  | 'staff.read'
  | 'staff.manage'
  | 'guardian.read'
  | 'guardian.manage'
  // Import can rewrite an entire roll in one call, so it is separate from
  // student.manage rather than implied by it.
  | 'import.read'
  | 'import.execute'
  // R2 — attendance, calendar, notices
  | 'attendance.read'
  // Marking is a claim about a child being in a room. Teachers hold it at 'own'
  // scope, which the server resolves to the sections they actually teach.
  | 'attendance.mark'
  | 'attendance.report'
  | 'staff_attendance.read'
  | 'staff_attendance.mark'
  | 'calendar.read'
  | 'calendar.manage'
  | 'notice.read'
  | 'notice.manage'
  // Publishing pushes to every parent's phone and cannot be recalled, so it is
  // not implied by notice.manage.
  | 'notice.publish'
  // R3 — fees and the ledger. Four fee permissions rather than one: the person
  // who takes money at the counter must not be able to change what is owed, and
  // waiving is giving away the school's money.
  | 'fee.read'
  | 'fee.manage'
  | 'fee.collect'
  | 'fee.waive'
  | 'ledger.read'
  // Posting a manual journal entry bypasses every fee workflow, so it is never
  // implied by ledger.read and is not granted to the accountant by default.
  | 'ledger.post'

  // R4
  | 'timetable.read'
  | 'timetable.manage';

/**
 * How much the holder can see:
 *   own    — only their own rows (a parent's children)
 *   branch — their branch
 *   school — every branch in the school
 */
export type PermissionScope = 'own' | 'branch' | 'school';

export type PermissionSet = Partial<Record<PermissionCode, PermissionScope>>;

const SCOPE_RANK: Record<PermissionScope, number> = {
  own: 0,
  branch: 1,
  school: 2,
};

/** Does the holder have this permission at all? */
export function can(perms: PermissionSet, code: PermissionCode): boolean {
  return perms[code] !== undefined;
}

/** Does the holder have it at `min` scope or wider? */
export function canAtScope(
  perms: PermissionSet,
  code: PermissionCode,
  min: PermissionScope,
): boolean {
  const held = perms[code];
  return held !== undefined && SCOPE_RANK[held] >= SCOPE_RANK[min];
}

export function canAny(perms: PermissionSet, codes: readonly PermissionCode[]): boolean {
  return codes.some((c) => can(perms, c));
}
