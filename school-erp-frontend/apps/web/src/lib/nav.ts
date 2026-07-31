import type { PermissionCode } from '@erp/types';

/**
 * The sidebar is derived from the permission set, not from the role. Roles are
 * editable per school (the Roles & Permissions screen), so hard-coding
 * `role === 'accountant'` anywhere in the UI would go stale the first time a
 * school clones a role and tweaks it.
 *
 * Every R1+ module appends an entry here with its own permission code.
 */
export interface NavItem {
  href: string;
  label: string;
  /** Undefined = visible to any authenticated user. */
  permission?: PermissionCode;
  section: 'Overview' | 'Daily' | 'Academics' | 'School' | 'Platform';
  platformOnly?: boolean;
}

export const NAV: readonly NavItem[] = [
  { href: '/dashboard', label: 'Dashboard', section: 'Overview' },

  // R2. Daily sits above Academics because section order follows this array, and
  // attendance is the screen a teacher opens every morning — everything below it
  // is occasional by comparison.
  {
    href: '/attendance',
    label: 'Attendance',
    permission: 'attendance.read',
    section: 'Daily',
  },
  {
    href: '/attendance/report',
    label: 'Attendance report',
    permission: 'attendance.read',
    section: 'Daily',
  },
  {
    href: '/notices',
    label: 'Notices',
    permission: 'notice.read',
    section: 'Daily',
  },

  {
    href: '/students',
    label: 'Students',
    permission: 'student.read',
    section: 'Academics',
  },
  {
    href: '/classes',
    label: 'Classes',
    permission: 'academics.read',
    section: 'Academics',
  },
  {
    href: '/staff',
    label: 'Staff',
    permission: 'staff.read',
    section: 'Academics',
  },

  // R3. Fees sits in Academics rather than School because the accountant and the
  // office open it daily, alongside students, not with the once-a-year settings.
  {
    href: '/fees',
    label: 'Fees',
    permission: 'fee.read',
    section: 'Academics',
  },
  // Collection is Daily, not Academics: the counter opens it every morning, and
  // it is gated on fee.collect rather than fee.read so a parent who can see
  // their own fees never sees a link to the till.
  {
    href: '/fees/collect',
    label: 'Collect fees',
    permission: 'fee.collect',
    section: 'Daily',
  },
  {
    href: '/fees/dues',
    label: 'Fees due',
    permission: 'fee.read',
    section: 'Academics',
  },
  // Gateway setup is a once-a-year School task, not a daily one, and it is gated
  // on fee.manage because it decides where the school's money lands.
  {
    href: '/fees/online',
    label: 'Online payment',
    permission: 'fee.manage',
    section: 'School',
  },

  {
    href: '/calendar',
    label: 'Calendar',
    permission: 'calendar.read',
    section: 'School',
  },
  {
    href: '/imports',
    label: 'Import data',
    permission: 'import.read',
    section: 'School',
  },
  {
    href: '/branches',
    label: 'Branches',
    permission: 'tenant.read',
    section: 'School',
  },

  // /roles and /schools were listed here from R0 but the pages were never built,
  // so anyone holding role.read got a 404 from the sidebar. Re-add each line in
  // the same commit as its page — a nav entry is not a placeholder.
];

export function visibleNav(
  has: (code: PermissionCode) => boolean,
  isPlatformAdmin: boolean,
): NavItem[] {
  return NAV.filter((item) => {
    if (item.platformOnly) return isPlatformAdmin;
    // A platform admin has no tenant, so every school-scoped page would 400 with
    // tenant_required. Show them only their own console.
    if (isPlatformAdmin) return item.section === 'Overview';
    return item.permission ? has(item.permission) : true;
  });
}
