import type { Timestamp, UUID } from './api';

export type SchoolTier = 'pool' | 'bridge' | 'silo';
export type SchoolStatus = 'provisioning' | 'active' | 'suspended' | 'deleted';

export interface School {
  id: UUID;
  name: string;
  slug: string;
  schema_name: string;
  tier: SchoolTier;
  status: SchoolStatus;
  contact_email: string | null;
  contact_phone: string | null;
  created_at: Timestamp;
}

export interface Branch {
  id: UUID;
  name: string;
  code: string;
  address: string | null;
  city: string | null;
  state: string | null;
  pincode: string | null;
  phone: string | null;
  email: string | null;
  is_primary: boolean;
  is_active: boolean;
  created_at: Timestamp;
}

export interface Role {
  id: UUID;
  key: string;
  name: string;
  description: string | null;
  is_system: boolean;
}

export interface CreateBranchRequest {
  name: string;
  code: string;
  address?: string;
  city?: string;
  state?: string;
  pincode?: string;
  phone?: string;
  email?: string;
}

export interface ProvisionSchoolRequest {
  name: string;
  slug: string;
  contact_email?: string;
  contact_phone?: string;
  branch_name: string;
  branch_code: string;
  admin_name: string;
  admin_email: string;
  admin_phone?: string;
  admin_password: string;
}

export interface ProvisionSchoolResponse {
  school: School;
  branch: Branch;
  admin_user_id: UUID;
  migrations_applied: number;
  warning?: string;
}
