import type { Timestamp, UUID } from './api';

/**
 * Money is a STRING on the wire, never a number.
 *
 * JavaScript numbers are float64, which cannot represent 0.1 — so parsing an
 * amount into a number would reintroduce exactly the rounding error the Go side
 * (ledger.Money, an int64 of paise) exists to prevent. Amounts arrive as
 * "1500.50" and should be displayed as-is, or parsed with `toPaise` below when
 * arithmetic is genuinely needed.
 */
export type Money = string;

/** Parse a wire amount into whole paise, exactly. */
export function toPaise(amount: Money): number {
  const parts = amount.trim().replace(/^\+/, '').split('.');
  const whole = parts[0] ?? '0';
  const frac = parts[1] ?? '';
  const sign = whole.startsWith('-') ? -1 : 1;
  const rupees = Math.abs(parseInt(whole, 10) || 0);
  const paise = parseInt((frac + '00').slice(0, 2), 10) || 0;
  return sign * (rupees * 100 + paise);
}

/** Render paise back to the wire/display form. */
export function fromPaise(paise: number): Money {
  const sign = paise < 0 ? '-' : '';
  const abs = Math.abs(paise);
  return `${sign}${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, '0')}`;
}

/** ₹1,500.50 — Indian digit grouping, which is not the same as en-US. */
export function formatMoney(amount: Money): string {
  const paise = toPaise(amount);
  return new Intl.NumberFormat('en-IN', {
    style: 'currency',
    currency: 'INR',
    minimumFractionDigits: 2,
  }).format(paise / 100);
}

export interface FeeHead {
  id: UUID;
  code: string;
  name: string;
  /** Which ledger account this head posts to. */
  income_account_code: string;
  is_recurring: boolean;
  /** Refundable heads are a liability (money held), not income. */
  is_refundable: boolean;
  is_active: boolean;
  sort_order: number;
}

export interface FeeTerm {
  id: UUID;
  session_id: UUID;
  name: string;
  sequence: number;
  due_date: string;
  grace_until?: string | null;
}

export interface FeeStructure {
  id: UUID;
  branch_id: UUID;
  session_id: UUID;
  class_id?: UUID | null;
  class_name?: string;
  name: string;
  /** Published structures are frozen — invoices have been raised against them. */
  is_published: boolean;
  is_active: boolean;
  items?: FeeStructureItem[];
  annual_total: Money;
  created_at: Timestamp;
}

export interface FeeStructureItem {
  id: UUID;
  fee_head_id: UUID;
  head_code: string;
  head_name: string;
  term_id: UUID;
  term_name: string;
  term_sequence: number;
  amount: Money;
}

export interface FeeAssignment {
  id: UUID;
  enrollment_id: UUID;
  student_id: UUID;
  student_name: string;
  admission_no: string;
  structure_id: UUID;
  structure_name: string;
  assigned_on: string;
  concessions?: FeeConcession[];
}

export interface FeeConcession {
  id: UUID;
  assignment_id: UUID;
  fee_head_id?: UUID | null;
  head_name?: string;
  term_id?: UUID | null;
  term_name?: string;
  reason: string;
  /** Exactly one of amount / percent is set. */
  amount?: Money | null;
  percent?: string | null;
  created_at: Timestamp;
}

/** One head in one term, after concessions. */
export interface FeeDueLine {
  term_id: UUID;
  term_name: string;
  term_sequence: number;
  due_date: string;
  fee_head_id: UUID;
  head_code: string;
  head_name: string;
  gross: Money;
  concession: Money;
  net: Money;
}

/** One instalment, which is what a parent actually sees. */
export interface FeeTermDue {
  term_id: UUID;
  term_name: string;
  term_sequence: number;
  due_date: string;
  lines: FeeDueLine[];
  gross: Money;
  concession: Money;
  net: Money;
}

export interface FeeDemand {
  enrollment_id: UUID;
  student_id: UUID;
  student_name: string;
  structure_id: UUID;
  /** Empty when the student is enrolled but not yet on a fee plan. */
  terms: FeeTermDue[];
  gross: Money;
  concession: Money;
  net: Money;
}

// ─── requests ────────────────────────────────────────────────────────────────

export interface FeeHeadRequest {
  code: string;
  name: string;
  income_account_code?: string;
  is_recurring?: boolean;
  is_refundable?: boolean;
  sort_order?: number;
}

export interface FeeTermRequest {
  session_id?: UUID;
  name: string;
  sequence: number;
  due_date: string;
  grace_until?: string;
}

export interface FeeStructureRequest {
  /** Omit when the school has one branch; the server resolves it. */
  branch_id?: UUID;
  session_id?: UUID;
  class_id?: UUID | null;
  name: string;
  items: FeeItemRequest[];
}

export interface FeeItemRequest {
  fee_head_id: UUID;
  term_id: UUID;
  amount: Money;
}

/** Clone a structure into another branch of the same school, another session, or both. */
export interface CopyStructureRequest {
  branch_id?: UUID;
  session_id?: UUID;
  class_id?: UUID | null;
  name: string;
  /** 110 = a 10% increase. Omit for an exact copy. */
  adjust_percent?: string;
}

export interface AssignFeeRequest {
  enrollment_id?: UUID;
  student_id?: UUID;
  structure_id: UUID;
}

export interface BulkAssignFeeRequest {
  section_id: UUID;
  structure_id: UUID;
  /** Overwrite students already on a plan. Off by default. */
  replace?: boolean;
}

export interface BulkAssignResult {
  assigned: number;
  skipped: number;
  replaced: number;
}

export interface ConcessionRequest {
  fee_head_id?: UUID | null;
  term_id?: UUID | null;
  reason: string;
  /** Exactly one of these. */
  amount?: Money;
  percent?: string;
}

// ─── configuration the UI must render from, never hard-code ──────────────────

/**
 * How a school takes money. Fetched, never a literal list in a component: one
 * school accepts cash and cheque only, another adds UPI this year. A hard-coded
 * dropdown would make that a deploy.
 */
export interface PaymentMode {
  id: UUID;
  code: string;
  name: string;
  /** null = available at every branch. */
  branch_id?: UUID | null;
  /** Which ledger account the money lands in. */
  account_code: string;
  /** Cheque and NEFT need a number; cash does not. Drives the collection form. */
  requires_reference: boolean;
  /** Settled by a gateway webhook rather than at a counter. */
  is_online: boolean;
  is_active: boolean;
  sort_order: number;
}

export interface PaymentModeRequest {
  code: string;
  name: string;
  branch_id?: UUID;
  account_code?: string;
  requires_reference?: boolean;
  is_online?: boolean;
  sort_order?: number;
}

export type LateFeeMode = 'none' | 'flat' | 'per_day' | 'percent';

/** One branch's fee policy. Every field is something schools disagree about. */
export interface FeeSettings {
  branch_id: UUID;
  /** Tokens: {PREFIX} {SESSION} {BRANCH} {SEQ}. */
  receipt_prefix: string;
  receipt_format: string;
  receipt_seq_pad: number;
  receipt_next_seq: number;
  late_fee_mode: LateFeeMode;
  late_fee_value: Money;
  late_fee_cap?: Money | null;
  allow_part_payment: boolean;
  allow_out_of_order: boolean;
}

export interface FeeSettingsRequest {
  branch_id?: UUID;
  receipt_prefix?: string;
  receipt_format?: string;
  receipt_seq_pad?: number;
  late_fee_mode?: LateFeeMode;
  late_fee_value?: Money;
  late_fee_cap?: Money | null;
  allow_part_payment?: boolean;
  allow_out_of_order?: boolean;
}

// ─── stage 4: invoices, receipts, passbook ───────────────────────────────────

/** One term's demand, frozen the day it was raised. */
export interface Invoice {
  id: UUID;
  branch_id: UUID;
  student_id: UUID;
  student_name?: string;
  admission_no?: string;
  session_id: UUID;
  assignment_id: UUID;
  enrollment_id: UUID;
  term_id: UUID;
  term_name: string;
  term_sequence: number;
  issue_date: string;
  due_date: string;
  gross: Money;
  concession: Money;
  net: Money;
  /** Derived from the allocations server-side, never a stored column. */
  paid: Money;
  outstanding: Money;
  status: 'issued' | 'cancelled';
  cancelled_reason?: string;
  ledger_txn_id?: UUID;
  lines?: InvoiceLine[];
  created_at: Timestamp;
  is_overdue: boolean;
  days_past_due?: number;
  /** What the branch's late-fee policy WOULD add. Nothing is charged yet. */
  late_fee_estimated?: Money;
}

export interface InvoiceLine {
  id: UUID;
  fee_head_id: UUID;
  head_code: string;
  head_name: string;
  /** Frozen at issue, so renaming a head later cannot rewrite an old receipt. */
  account_code: string;
  gross: Money;
  concession: Money;
  net: Money;
}

export interface Payment {
  id: UUID;
  branch_id: UUID;
  student_id: UUID;
  student_name?: string;
  admission_no?: string;
  class_name?: string;
  session_id: UUID;
  enrollment_id?: UUID;
  receipt_no: string;
  receipt_date: string;
  payment_mode_id: UUID;
  mode_code: string;
  mode_name: string;
  account_code: string;
  amount: Money;
  /** What settled invoices. */
  allocated: Money;
  /** The remainder, held as a liability rather than counted as income. */
  advance: Money;
  reference?: string;
  remarks?: string;
  status: 'posted' | 'cancelled';
  cancelled_reason?: string;
  cancelled_at?: Timestamp;
  ledger_txn_id?: UUID;
  reversal_txn_id?: UUID;
  allocations?: PaymentAllocation[];
  created_at: Timestamp;
}

export interface PaymentAllocation {
  invoice_id: UUID;
  term_name?: string;
  term_sequence?: number;
  amount: Money;
}

export interface PassbookEntry {
  date: string;
  description: string;
  ref_type: string;
  ref_id?: UUID;
  receipt_no?: string;
  charge: Money;
  credit: Money;
  /** Running total. Negative means the school is holding an advance. */
  balance: Money;
}

export interface Passbook {
  student_id: UUID;
  student_name: string;
  admission_no: string;
  entries: PassbookEntry[];
  total_billed: Money;
  total_paid: Money;
  balance: Money;
}

/** Everything the collection screen needs in one call, policy included. */
export interface StudentAccount {
  student_id: UUID;
  student_name: string;
  admission_no: string;
  class_name?: string;
  branch_id: UUID;
  invoices: Invoice[];
  payments: Payment[];
  billed: Money;
  paid: Money;
  outstanding: Money;
  advance: Money;
  /** The branch's own rules — the form is built from these, not from constants. */
  allow_part_payment: boolean;
  allow_out_of_order: boolean;
}

export interface GenerateInvoicesRequest {
  term_id: UUID;
  branch_id?: UUID;
  section_id?: UUID;
  class_id?: UUID;
  student_id?: UUID;
  issue_date?: string;
  dry_run?: boolean;
}

export interface GenerateResult {
  term_name: string;
  issued: number;
  /** Already invoiced. Generation is idempotent, so this is normal, not an error. */
  skipped: number;
  unpublished: number;
  no_structure: number;
  total_billed: Money;
  dry_run: boolean;
  unpublished_structures?: string[];
}

export interface CollectRequest {
  student_id: UUID;
  payment_mode_id: UUID;
  amount: Money;
  receipt_date?: string;
  reference?: string;
  remarks?: string;
  /** Omit to settle the oldest instalments first. */
  allocations?: AllocationRequest[];
  idempotency_key?: string;
}

export interface AllocationRequest {
  invoice_id: UUID;
  amount: Money;
}

export interface DuesRow {
  student_id: UUID;
  student_name: string;
  admission_no: string;
  class_name?: string;
  section_name?: string;
  guardian_phone?: string;
  billed: Money;
  paid: Money;
  outstanding: Money;
  oldest_due_date?: string;
  days_past_due?: number;
}

export interface DuesReport {
  rows: DuesRow[] | null;
  total: number;
  billed: Money;
  paid: Money;
  outstanding: Money;
}

export interface DayBookMode {
  mode_code: string;
  mode_name: string;
  count: number;
  total: Money;
}

export interface DayBook {
  date: string;
  branch_id: UUID;
  modes: DayBookMode[];
  payments: Payment[];
  total: Money;
  count: number;
}
