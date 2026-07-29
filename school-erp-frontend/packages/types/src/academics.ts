import type { Timestamp, UUID } from './api';

export interface Session {
  id: UUID;
  name: string;
  start_date: string;
  end_date: string;
  is_active: boolean;
  created_at: Timestamp;
}

export interface CreateSessionRequest {
  name: string;
  start_date: string;
  end_date: string;
  activate?: boolean;
}

export interface Section {
  id: UUID;
  class_id: UUID;
  name: string;
  capacity: number | null;
  class_teacher_id: UUID | null;
  class_teacher?: string;
  room: string | null;
  student_count: number;
  created_at: Timestamp;
}

export interface Class {
  id: UUID;
  branch_id: UUID;
  session_id: UUID;
  name: string;
  /** Numeric ordering; Nursery -2, LKG -1, UKG 0, I = 1. Promotion is arithmetic. */
  level: number;
  sections: Section[];
  student_count: number;
  created_at: Timestamp;
}

export interface CreateClassRequest {
  name: string;
  level: number;
  branch_id?: UUID;
  session_id?: UUID;
  sections?: CreateSectionRequest[];
}

export interface CreateSectionRequest {
  name: string;
  capacity?: number;
  class_teacher_id?: UUID;
  room?: string;
}

export type SubjectType = 'core' | 'elective' | 'co_scholastic' | 'language';

export interface Subject {
  id: UUID;
  branch_id: UUID;
  code: string;
  name: string;
  type: SubjectType;
  is_graded: boolean;
  created_at: Timestamp;
}

export interface CreateSubjectRequest {
  code: string;
  name: string;
  type?: SubjectType;
  is_graded?: boolean;
  branch_id?: UUID;
}

export interface AssignSubjectRequest {
  subject_id: UUID;
  teacher_id?: UUID;
  section_id?: UUID;
  is_optional?: boolean;
}
