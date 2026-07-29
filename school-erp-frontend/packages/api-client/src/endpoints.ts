import type {
  AdmitRequest,
  ApiErrorBody,
  AssignSubjectRequest,
  Branch,
  ChangePasswordRequest,
  Class,
  CreateBranchRequest,
  CreateClassRequest,
  CreateSectionRequest,
  CreateSessionRequest,
  CreateStaffRequest,
  CreateSubjectRequest,
  Guardian,
  GuardianRequest,
  ImportEntity,
  ImportJob,
  ImportOnError,
  ImportRow,
  ImportRowStatus,
  ImportUploadResponse,
  LoginRequest,
  LoginResponse,
  Lookup,
  MeResponse,
  ProvisionSchoolRequest,
  ProvisionSchoolResponse,
  Role,
  School,
  Section,
  Session,
  Staff,
  Student,
  StudentListQuery,
  Subject,
  TokenPair,
  TransferRequest,
  UUID,
} from '@erp/types';
import type { ApiClient } from './client';
import { ApiError } from './errors';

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

export const academics = (c: ApiClient) => ({
  listSessions: () => c.get<Session[]>('/api/v1/sessions'),
  activeSession: () => c.get<Session>('/api/v1/sessions/active'),
  createSession: (body: CreateSessionRequest) => c.post<Session>('/api/v1/sessions', body),
  activateSession: (id: UUID) => c.post<Session>(`/api/v1/sessions/${id}/activate`),

  listClasses: (sessionId?: UUID) =>
    c.get<Class[]>('/api/v1/classes', { query: { session_id: sessionId } }),
  createClass: (body: CreateClassRequest) => c.post<Class>('/api/v1/classes', body),
  listSections: (classId: UUID) => c.get<Section[]>(`/api/v1/classes/${classId}/sections`),
  createSection: (classId: UUID, body: CreateSectionRequest) =>
    c.post<Section>(`/api/v1/classes/${classId}/sections`, body),
  assignSubject: (classId: UUID, body: AssignSubjectRequest) =>
    c.post<void>(`/api/v1/classes/${classId}/subjects`, body),

  listSubjects: () => c.get<Subject[]>('/api/v1/subjects'),
  createSubject: (body: CreateSubjectRequest) => c.post<Subject>('/api/v1/subjects', body),
});

export const staff = (c: ApiClient) => ({
  list: (query: { search?: string; status?: string; page?: number; per_page?: number } = {}) =>
    c.paginated<Staff[]>('/api/v1/staff', { query }),
  get: (id: UUID) => c.get<Staff>(`/api/v1/staff/${id}`),
  create: (body: CreateStaffRequest) => c.post<Staff>('/api/v1/staff', body),
  update: (id: UUID, body: Partial<CreateStaffRequest> & { status?: string }) =>
    c.patch<Staff>(`/api/v1/staff/${id}`, body),
  /** Active staff only — for class-teacher and subject-teacher pickers. */
  teachers: () => c.get<Lookup[]>('/api/v1/staff/teachers'),
});

export const students = (c: ApiClient) => ({
  list: (query: StudentListQuery = {}) =>
    c.paginated<Student[]>('/api/v1/students', { query: query as Record<string, string | number> }),
  get: (id: UUID) => c.get<Student>(`/api/v1/students/${id}`),
  admit: (body: AdmitRequest) => c.post<Student>('/api/v1/students', body),
  update: (id: UUID, body: Record<string, unknown>) =>
    c.patch<Student>(`/api/v1/students/${id}`, body),
  transfer: (id: UUID, body: TransferRequest) =>
    c.post<Student>(`/api/v1/students/${id}/transfer`, body),
  listGuardians: (id: UUID) => c.get<Guardian[]>(`/api/v1/students/${id}/guardians`),
  addGuardian: (id: UUID, body: GuardianRequest) =>
    c.post<Guardian>(`/api/v1/students/${id}/guardians`, body),
});

export const imports = (c: ApiClient) => ({
  listJobs: () => c.get<ImportJob[]>('/api/v1/imports'),
  getJob: (id: UUID) => c.get<ImportJob>(`/api/v1/imports/${id}`),
  listRows: (id: UUID, status?: ImportRowStatus, limit = 100) =>
    c.get<ImportRow[]>(`/api/v1/imports/${id}/rows`, { query: { status, limit } }),

  /**
   * Upload is multipart, so it bypasses the JSON client. It still needs the
   * access token and the same refresh-on-401 behaviour, which is why the token
   * is threaded in rather than the screen calling fetch itself.
   */
  upload: async (
    baseUrl: string,
    token: string,
    file: File,
    entity: ImportEntity,
    onError: ImportOnError = 'strict',
  ): Promise<ImportUploadResponse> => {
    const form = new FormData();
    form.append('file', file);
    form.append('entity', entity);
    form.append('on_error', onError);

    const res = await fetch(`${baseUrl}/api/v1/imports`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${token}` },
      body: form,
    });
    const body = (await res.json()) as { data?: ImportUploadResponse; error?: ApiErrorBody };
    if (!res.ok || !body.data) {
      throw new ApiError(res.status, body.error ?? { code: 'internal_error', message: 'Upload failed' });
    }
    return body.data;
  },

  commit: (id: UUID) => c.post<ImportJob>(`/api/v1/imports/${id}/commit`),

  templateUrl: (baseUrl: string, entity: ImportEntity) =>
    `${baseUrl}/api/v1/imports/templates/${entity}`,
  errorCsvUrl: (baseUrl: string, id: UUID) => `${baseUrl}/api/v1/imports/${id}/errors.csv`,
});

export function createApi(c: ApiClient) {
  return {
    auth: auth(c),
    tenant: tenant(c),
    platform: platform(c),
    academics: academics(c),
    staff: staff(c),
    students: students(c),
    imports: imports(c),
  };
}

export type Api = ReturnType<typeof createApi>;
