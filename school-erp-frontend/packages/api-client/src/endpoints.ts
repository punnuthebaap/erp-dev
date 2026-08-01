import type {
  AdmitRequest,
  ApiErrorBody,
  AssignFeeRequest,
  AssignSubjectRequest,
  AttendanceSettings,
  BulkAssignFeeRequest,
  BulkAssignResult,
  Branch,
  ChangePasswordRequest,
  Class,
  CreateBranchRequest,
  CreateClassRequest,
  CreateSectionRequest,
  CreateSessionRequest,
  CreateNoticeRequest,
  CreateStaffRequest,
  CreateSubjectRequest,
  ConcessionRequest,
  CopyStructureRequest,
  FeeAssignment,
  FeeDemand,
  FeeHead,
  FeeHeadRequest,
  FeeItemRequest,
  FeeStructure,
  FeeStructureRequest,
  FeeTerm,
  FeeTermRequest,
  FeeSettings,
  FeeSettingsRequest,
  Invoice,
  Payment,
  Passbook,
  StudentAccount,
  GenerateInvoicesRequest,
  GenerateResult,
  CollectRequest,
  DuesReport,
  DayBook,
  PaymentProvider,
  PaymentGateway,
  PaymentGatewayRequest,
  PaymentOrder,
  Checkout,
  CreateOrderRequest,
  WebhookEvent,
  BellSchedule,
  BellScheduleRequest,
  BellPeriodRequest,
  WorkingDay,
  WorkingDayRequest,
  TimetableGrid,
  TimetableSlot,
  TimetableSlotRequest,
  TeacherLoad,
  PaymentMode,
  PaymentModeRequest,
  Guardian,
  GuardianRequest,
  Holiday,
  HolidayRequest,
  ImportEntity,
  ImportJob,
  ImportOnError,
  ImportRow,
  ImportRowStatus,
  ImportUploadResponse,
  LoginRequest,
  LoginResponse,
  Lookup,
  MarkRequest,
  MarkResult,
  MeResponse,
  Notice,
  NoticeStatus,
  Notification,
  ProvisionSchoolRequest,
  ProvisionSchoolResponse,
  PublishResult,
  Role,
  Roster,
  School,
  Section,
  SectionSummary,
  Session,
  Staff,
  StaffMarkRequest,
  StaffRoster,
  Student,
  StudentAttendance,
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
    c.post<TokenPair>('/api/v1/auth/refresh', { refresh_token: refreshToken }, { anonymous: true }),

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
  list: (
    query: {
      search?: string;
      status?: string;
      page?: number;
      per_page?: number;
    } = {},
  ) => c.paginated<Staff[]>('/api/v1/staff', { query }),
  get: (id: UUID) => c.get<Staff>(`/api/v1/staff/${id}`),
  create: (body: CreateStaffRequest) => c.post<Staff>('/api/v1/staff', body),
  update: (id: UUID, body: Partial<CreateStaffRequest> & { status?: string }) =>
    c.patch<Staff>(`/api/v1/staff/${id}`, body),
  /** Active staff only — for class-teacher and subject-teacher pickers. */
  teachers: () => c.get<Lookup[]>('/api/v1/staff/teachers'),
});

export const students = (c: ApiClient) => ({
  list: (query: StudentListQuery = {}) =>
    c.paginated<Student[]>('/api/v1/students', {
      query: query as Record<string, string | number>,
    }),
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
    c.get<ImportRow[]>(`/api/v1/imports/${id}/rows`, {
      query: { status, limit },
    }),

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
    const body = (await res.json()) as {
      data?: ImportUploadResponse;
      error?: ApiErrorBody;
    };
    if (!res.ok || !body.data) {
      throw new ApiError(
        res.status,
        body.error ?? { code: 'internal_error', message: 'Upload failed' },
      );
    }
    return body.data;
  },

  commit: (id: UUID) => c.post<ImportJob>(`/api/v1/imports/${id}/commit`),

  /**
   * Both of these are authenticated GETs, so they go through the client rather
   * than being handed to the browser as a URL. A link navigation carries no
   * Authorization header — the access token is deliberately not in a cookie —
   * so the previous `templateUrl`/`errorCsvUrl` helpers produced a 401 every
   * time. Pair with `saveFile` from this package.
   */
  downloadTemplate: (entity: ImportEntity) => c.download(`/api/v1/imports/templates/${entity}`),
  downloadErrorCsv: (id: UUID) => c.download(`/api/v1/imports/${id}/errors.csv`),
});

export const attendance = (c: ApiClient) => ({
  roster: (sectionId: UUID, date?: string, period = 0) =>
    c.get<Roster>('/api/v1/attendance/roster', {
      query: { section_id: sectionId, date, period },
    }),
  mark: (body: MarkRequest) => c.post<MarkResult>('/api/v1/attendance/mark', body),
  summary: (sectionId: UUID, from?: string, to?: string) =>
    c.get<SectionSummary>('/api/v1/attendance/summary', {
      query: { section_id: sectionId, from, to },
    }),
  student: (studentId: UUID, from?: string, to?: string) =>
    c.get<StudentAttendance>(`/api/v1/attendance/student/${studentId}`, {
      query: { from, to },
    }),

  staffRoster: (date?: string) =>
    c.get<StaffRoster>('/api/v1/attendance/staff', { query: { date } }),
  markStaff: (body: StaffMarkRequest) =>
    c.post<{ date: string; marked: number; skipped: number }>(
      '/api/v1/attendance/staff/mark',
      body,
    ),
});

export const calendar = (c: ApiClient) => ({
  settings: () => c.get<AttendanceSettings>('/api/v1/calendar/settings'),
  listHolidays: () => c.get<Holiday[]>('/api/v1/calendar/holidays'),
  createHoliday: (body: HolidayRequest) => c.post<Holiday>('/api/v1/calendar/holidays', body),
  deleteHoliday: (id: UUID) => c.delete<void>(`/api/v1/calendar/holidays/${id}`),
});

export const notices = (c: ApiClient) => ({
  /** Returns the authoring view to notice.manage holders and the inbox to everyone else. */
  list: (status?: NoticeStatus) => c.get<Notice[]>('/api/v1/notices', { query: { status } }),
  get: (id: UUID) => c.get<Notice>(`/api/v1/notices/${id}`),
  create: (body: CreateNoticeRequest) => c.post<Notice>('/api/v1/notices', body),
  update: (id: UUID, body: Partial<CreateNoticeRequest>) =>
    c.patch<Notice>(`/api/v1/notices/${id}`, body),
  /** Omit publishAt to send now. Irreversible. */
  publish: (id: UUID, publishAt?: string) =>
    c.post<PublishResult>(`/api/v1/notices/${id}/publish`, {
      publish_at: publishAt ?? '',
    }),
  markRead: (id: UUID) => c.post<void>(`/api/v1/notices/${id}/read`),
});

export const fees = (c: ApiClient) => ({
  // Configuration. Everything here is data a school edits for itself — heads,
  // terms and structures are never hard-coded on either side of the wire.
  listHeads: (includeInactive = false) =>
    c.get<FeeHead[]>('/api/v1/fees/heads', { query: { all: includeInactive } }),
  createHead: (body: FeeHeadRequest) => c.post<FeeHead>('/api/v1/fees/heads', body),

  listTerms: (sessionId?: UUID) =>
    c.get<FeeTerm[]>('/api/v1/fees/terms', { query: { session_id: sessionId } }),
  createTerm: (body: FeeTermRequest) => c.post<FeeTerm>('/api/v1/fees/terms', body),

  listStructures: (query: { session_id?: UUID; class_id?: UUID } = {}) =>
    c.get<FeeStructure[]>('/api/v1/fees/structures', { query }),
  getStructure: (id: UUID) => c.get<FeeStructure>(`/api/v1/fees/structures/${id}`),
  createStructure: (body: FeeStructureRequest) =>
    c.post<FeeStructure>('/api/v1/fees/structures', body),
  updateItems: (id: UUID, items: FeeItemRequest[]) =>
    c.put<FeeStructure>(`/api/v1/fees/structures/${id}/items`, { items }),
  /** Irreversible: a published structure's amounts can never be edited again. */
  publishStructure: (id: UUID) => c.post<FeeStructure>(`/api/v1/fees/structures/${id}/publish`),
  /** Clone into another branch of the same school, another session, or both. */
  copyStructure: (id: UUID, body: CopyStructureRequest) =>
    c.post<FeeStructure>(`/api/v1/fees/structures/${id}/copy`, body),

  // Configuration the UI renders from rather than hard-coding a list.
  listPaymentModes: (includeInactive = false) =>
    c.get<PaymentMode[]>('/api/v1/fees/payment-modes', { query: { all: includeInactive } }),
  createPaymentMode: (body: PaymentModeRequest) =>
    c.post<PaymentMode>('/api/v1/fees/payment-modes', body),
  setPaymentModeActive: (id: UUID, isActive: boolean) =>
    c.patch<void>(`/api/v1/fees/payment-modes/${id}`, { is_active: isActive }),

  settings: (branchId?: UUID) =>
    c.get<FeeSettings>('/api/v1/fees/settings', { query: { branch_id: branchId } }),
  updateSettings: (body: FeeSettingsRequest) => c.patch<FeeSettings>('/api/v1/fees/settings', body),

  // Assignment.
  assign: (body: AssignFeeRequest) => c.post<FeeAssignment>('/api/v1/fees/assign', body),
  bulkAssign: (body: BulkAssignFeeRequest) =>
    c.post<BulkAssignResult>('/api/v1/fees/assign/section', body),

  // Per student. Narrowed to 'own' server-side for parents and students.
  assignment: (studentId: UUID) => c.get<FeeAssignment>(`/api/v1/fees/students/${studentId}`),
  demand: (studentId: UUID) => c.get<FeeDemand>(`/api/v1/fees/students/${studentId}/demand`),

  addConcession: (studentId: UUID, body: ConcessionRequest) =>
    c.post<FeeAssignment>(`/api/v1/fees/students/${studentId}/concessions`, body),
  removeConcession: (studentId: UUID, concessionId: UUID) =>
    c.delete<void>(`/api/v1/fees/students/${studentId}/concessions/${concessionId}`),

  // ─── invoicing and collection ──────────────────────────────────────────────

  /** Raising bills is idempotent: a term already invoiced comes back as skipped. */
  generateInvoices: (body: GenerateInvoicesRequest) =>
    c.post<GenerateResult>('/api/v1/fees/invoices/generate', body),
  invoice: (id: UUID) => c.get<Invoice>(`/api/v1/fees/invoices/${id}`),
  cancelInvoice: (id: UUID, reason: string) =>
    c.post<Invoice>(`/api/v1/fees/invoices/${id}/cancel`, { reason }),

  collect: (body: CollectRequest) => c.post<Payment>('/api/v1/fees/collect', body),
  receipt: (id: UUID) => c.get<Payment>(`/api/v1/fees/receipts/${id}`),
  /** Cancelling posts a reversal; the receipt row stays, marked cancelled. */
  cancelReceipt: (id: UUID, reason: string) =>
    c.post<Payment>(`/api/v1/fees/receipts/${id}/cancel`, { reason }),

  account: (studentId: UUID) => c.get<StudentAccount>(`/api/v1/fees/students/${studentId}/account`),
  passbook: (studentId: UUID) => c.get<Passbook>(`/api/v1/fees/students/${studentId}/passbook`),

  dues: (
    query: {
      session_id?: UUID;
      branch_id?: UUID;
      class_id?: UUID;
      section_id?: UUID;
      term_id?: UUID;
      overdue?: boolean;
      limit?: number;
      offset?: number;
    } = {},
  ) => c.get<DuesReport>('/api/v1/fees/dues', { query }),

  dayBook: (query: { branch_id?: UUID; date?: string } = {}) =>
    c.get<DayBook>('/api/v1/fees/daybook', { query }),
});

export const payments = (c: ApiClient) => ({
  // What this build can actually verify. Rendered into the provider dropdown,
  // so a gateway added on the server appears without a client release.
  providers: () => c.get<PaymentProvider[]>('/api/v1/payments/providers'),

  gateways: () => c.get<PaymentGateway[]>('/api/v1/payments/gateways'),
  saveGateway: (body: PaymentGatewayRequest) =>
    c.put<PaymentGateway>('/api/v1/payments/gateways', body),

  // The delivery log, refusals included — the only thing that can answer
  // "the gateway says it delivered and we have no payment".
  webhookEvents: (problemsOnly = false) =>
    c.get<WebhookEvent[]>('/api/v1/payments/webhook-events', {
      query: { problems: problemsOnly || undefined },
    }),

  createOrder: (body: CreateOrderRequest) => c.post<Checkout>('/api/v1/payments/orders', body),
  orders: (studentId: UUID) =>
    c.get<PaymentOrder[]>(`/api/v1/payments/students/${studentId}/orders`),
});

export const timetable = (c: ApiClient) => ({
  // The shape of the school day — all of it editable per branch.
  schedules: (sessionId?: UUID) =>
    c.get<BellSchedule[]>('/api/v1/timetable/schedules', { query: { session_id: sessionId } }),
  createSchedule: (body: BellScheduleRequest) =>
    c.post<BellSchedule>('/api/v1/timetable/schedules', body),
  updatePeriods: (id: UUID, periods: BellPeriodRequest[]) =>
    c.put<BellSchedule>(`/api/v1/timetable/schedules/${id}/periods`, { periods }),
  deleteSchedule: (id: UUID) => c.delete<void>(`/api/v1/timetable/schedules/${id}`),

  workingWeek: (branchId?: UUID) =>
    c.get<WorkingDay[]>('/api/v1/timetable/week', { query: { branch_id: branchId } }),
  setWorkingDay: (body: WorkingDayRequest) => c.put<WorkingDay[]>('/api/v1/timetable/week', body),

  // Read as a wall chart, pivoted server-side.
  section: (sectionId: UUID) => c.get<TimetableGrid>(`/api/v1/timetable/sections/${sectionId}`),
  /** My week — resolved from the login, so a teacher needs no staff id. */
  mine: () => c.get<TimetableGrid>('/api/v1/timetable/me'),
  teacher: (staffId: UUID) => c.get<TimetableGrid>(`/api/v1/timetable/teachers/${staffId}`),

  setSlot: (body: TimetableSlotRequest) => c.put<TimetableSlot>('/api/v1/timetable/slots', body),
  deleteSlot: (id: UUID) => c.delete<void>(`/api/v1/timetable/slots/${id}`),

  load: (branchId?: UUID) =>
    c.get<TeacherLoad[]>('/api/v1/timetable/load', { query: { branch_id: branchId } }),
});

export const notifications = (c: ApiClient) => ({
  list: (limit = 50) => c.get<Notification[]>('/api/v1/notifications', { query: { limit } }),
  unreadCount: () => c.get<{ unread: number }>('/api/v1/notifications/unread-count'),
  markRead: (id: UUID) => c.post<void>(`/api/v1/notifications/${id}/read`),
  registerDevice: (token: string, platform: 'android' | 'ios' | 'web') =>
    c.post<void>('/api/v1/devices', { token, platform }),
  forgetDevice: (token: string) => c.delete<void>(`/api/v1/devices/${encodeURIComponent(token)}`),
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
    attendance: attendance(c),
    calendar: calendar(c),
    fees: fees(c),
    payments: payments(c),
    timetable: timetable(c),
    notices: notices(c),
    notifications: notifications(c),
  };
}

export type Api = ReturnType<typeof createApi>;
