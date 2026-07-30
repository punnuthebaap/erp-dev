import type { Timestamp, UUID } from './api';
import type { PermissionCode, PermissionScope } from './permissions';

/** The 8 brochure roles plus our own platform role. */
export type RoleKey =
  | 'platform_admin'
  | 'super_admin'
  | 'admin'
  | 'teacher'
  | 'accountant'
  | 'receptionist'
  | 'librarian'
  | 'student'
  | 'parent';

export type UserStatus = 'active' | 'invited' | 'suspended' | 'deleted';

export interface User {
  id: UUID;
  /** null = platform admin (us), not a school user. */
  tenant_id: UUID | null;
  /** null = school-wide scope (trust/management users). */
  branch_id: UUID | null;
  role_id: UUID | null;
  role_key: RoleKey;
  email: string | null;
  phone: string | null;
  full_name: string;
  status: UserStatus;
  must_change_password: boolean;
  last_login_at: Timestamp | null;
}

export interface TokenPair {
  access_token: string;
  refresh_token: string;
  expires_at: Timestamp;
  token_type: 'Bearer';
}

export interface LoginRequest {
  /** Email or phone — Indian staff and parents overwhelmingly use phone. */
  identifier: string;
  password: string;
  /**
   * The school's slug. Optional, and deliberately not on the sign-in form.
   *
   * Identifiers are unique per school rather than globally, so one phone number
   * can belong to a parent at two schools. Almost nobody is in that position, so
   * the server resolves the school from the password alone and only answers
   * `school_code_required` when it genuinely cannot. The form asks which school
   * at that point and resends with this set.
   */
  school_code?: string;
}

/** One option in a `school_code_required` response. */
export interface SchoolChoice {
  code: string;
  name: string;
}

export interface LoginResponse extends TokenPair {
  user: User;
}

export interface TenantSummary {
  id: UUID;
  name: string;
  slug: string;
}

export interface MeResponse {
  user: User;
  tenant?: TenantSummary;
  permissions: Partial<Record<PermissionCode, PermissionScope>>;
}

export interface ChangePasswordRequest {
  current_password: string;
  new_password: string;
}
