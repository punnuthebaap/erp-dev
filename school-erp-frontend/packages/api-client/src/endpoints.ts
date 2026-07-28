import type {
  Branch,
  ChangePasswordRequest,
  CreateBranchRequest,
  LoginRequest,
  LoginResponse,
  MeResponse,
  ProvisionSchoolRequest,
  ProvisionSchoolResponse,
  Role,
  School,
  TokenPair,
} from '@erp/types';
import type { ApiClient } from './client';

/**
 * One namespace per backend module, mirroring internal/modules/*. Every future
 * module adds a namespace here and nothing else changes — screens never call
 * fetch directly, so auth, refresh and error shaping stay in one place.
 */

export const auth = (c: ApiClient) => ({
  login: (body: LoginRequest) =>
    c.post<LoginResponse>('/api/v1/auth/login', body, { anonymous: true }),

  refresh: (refreshToken: string) =>
    c.post<TokenPair>(
      '/api/v1/auth/refresh',
      { refresh_token: refreshToken },
      { anonymous: true },
    ),

  /** Omitting the refresh token logs the user out of every device. */
  logout: (refreshToken?: string) =>
    c.post<void>('/api/v1/auth/logout', refreshToken ? { refresh_token: refreshToken } : {}),

  changePassword: (body: ChangePasswordRequest) =>
    c.post<void>('/api/v1/auth/change-password', body),

  me: () => c.get<MeResponse>('/api/v1/auth/me'),
});

export const tenant = (c: ApiClient) => ({
  listBranches: () => c.get<Branch[]>('/api/v1/branches'),
  createBranch: (body: CreateBranchRequest) => c.post<Branch>('/api/v1/branches', body),
  listRoles: () => c.get<Role[]>('/api/v1/roles'),
});

/** Platform console only — requires a platform admin token, not a school user. */
export const platform = (c: ApiClient) => ({
  listSchools: () => c.get<School[]>('/api/v1/schools'),
  provisionSchool: (body: ProvisionSchoolRequest) =>
    c.post<ProvisionSchoolResponse>('/api/v1/schools', body),
});

export function createApi(c: ApiClient) {
  return {
    auth: auth(c),
    tenant: tenant(c),
    platform: platform(c),
  };
}

export type Api = ReturnType<typeof createApi>;
