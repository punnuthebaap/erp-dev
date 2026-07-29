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
  section: 'Overview' | 'Academics' | 'School' | 'Platform';
  platformOnly?: boolean;
}

export const NAV: readonly NavItem[] = [
  { href: '/dashboard', label: 'Dashboard', section: 'Overview' },

  { href: '/students', label: 'Students', permission: 'student.read', section: 'Academics' },
  { href: '/classes', label: 'Classes', permission: 'academics.read', section: 'Academics' },
  { href: '/staff', label: 'Staff', permission: 'staff.read', section: 'Academics' },

  { href: '/imports', label: 'Import data', permission: 'import.read', section: 'School' },
  { href: '/branches', label: 'Branches', permission: 'tenant.read', section: 'School' },
  { href: '/roles', label: 'Roles & Permissions', permission: 'role.read', section: 'School' },

  { href: '/schools', label: 'Schools', section: 'Platform', platformOnly: true },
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
