import type { UUID } from './api';

/**
 * Notice board and the notification inbox. Mirrors internal/modules/notice.
 *
 * One list endpoint serves two shapes: someone with notice.manage gets the
 * authoring view (every status, read counts), everyone else gets what they are
 * addressed by. A parent never sees a draft.
 */

export type NoticeCategory = 'general' | 'holiday' | 'exam' | 'event' | 'fee' | 'urgent';
export type NoticeStatus = 'draft' | 'scheduled' | 'published' | 'archived';

export type NotifyChannel = 'in_app' | 'push' | 'sms' | 'whatsapp' | 'email';

/**
 * `role` targets accept only student, parent and staff. Anything narrower needs
 * the control database, which a school on its own instance cannot be joined to —
 * see Repository.Recipients. Use a class, section or individual target instead.
 */
export type TargetType = 'all' | 'role' | 'class' | 'section' | 'student' | 'staff';
export type TargetRole = 'student' | 'parent' | 'staff';

export interface NoticeTarget {
  target_type: TargetType;
  target_id?: UUID | null;
  role_key?: TargetRole | null;
  /** Server-resolved for display: 'VIII-A', 'All parents'. */
  label?: string;
}

export interface Notice {
  id: UUID;
  branch_id: UUID;
  title: string;
  body: string;
  category: NoticeCategory;
  attachment_key: string | null;
  status: NoticeStatus;
  publish_at: string | null;
  published_at: string | null;
  expires_on: string | null;
  is_pinned: boolean;
  channels: NotifyChannel[];
  targets?: NoticeTarget[];
  /** Reader view: has this user opened it. */
  is_read: boolean;
  /** Author view: how many recipients have. */
  read_count: number;
  created_at: string;
}

export interface CreateNoticeRequest {
  title: string;
  body: string;
  category?: NoticeCategory;
  attachment_key?: string;
  expires_on?: string;
  is_pinned?: boolean;
  channels?: NotifyChannel[];
  targets: NoticeTarget[];
  branch_id?: UUID;
}

export interface PublishResult {
  notice_id: UUID;
  status: NoticeStatus;
  recipients: number;
  queued: boolean;
}

// ─── inbox ───────────────────────────────────────────────────────────────────

export interface Notification {
  id: UUID;
  kind: string;
  subject: string | null;
  body: string;
  channel: NotifyChannel | null;
  status: 'pending' | 'sent' | 'failed' | 'skipped' | 'read';
  created_at: string;
  read_at: string | null;
}

export const NOTICE_CATEGORIES: ReadonlyArray<{
  value: NoticeCategory;
  label: string;
}> = [
  { value: 'general', label: 'General' },
  { value: 'event', label: 'Event' },
  { value: 'exam', label: 'Exam' },
  { value: 'holiday', label: 'Holiday' },
  { value: 'fee', label: 'Fees' },
  { value: 'urgent', label: 'Urgent' },
];
