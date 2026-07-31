import type { Timestamp, UUID } from './api';
import type { Money } from './fees';

/**
 * Online payment.
 *
 * The set of gateways is fetched from `GET /payments/providers`, never listed
 * here: adding one is a Go file on the server, and a hard-coded union in the
 * client would mean the dropdown could not show it until the client shipped too.
 */
export interface PaymentProvider {
  name: string;
  label: string;
}

export interface PaymentGateway {
  id: UUID;
  provider: string;
  label: string;
  display_name: string;
  branch_id?: UUID | null;
  /** Publishable key — this one is meant to reach the browser. */
  key_id: string;
  /**
   * Whether a secret is stored, never the secret itself. The server does not
   * select the secret columns into this shape at all, so there is no response
   * field to leak.
   */
  has_secret: boolean;
  has_webhook_secret: boolean;
  payment_mode_id?: UUID | null;
  is_test: boolean;
  is_active: boolean;
  /** Paste this into the gateway's dashboard. Built server-side so the school
   *  slug that routes deliveries cannot be mistyped. */
  webhook_url?: string;
  updated_at: Timestamp;
}

export interface PaymentGatewayRequest {
  provider: string;
  display_name?: string;
  branch_id?: UUID;
  /** Omit to leave unchanged; send "" to clear. A masked field must not blank it. */
  key_id?: string;
  key_secret?: string;
  webhook_secret?: string;
  payment_mode_id?: UUID;
  is_test?: boolean;
  is_active?: boolean;
}

export type PaymentOrderStatus = 'created' | 'paid' | 'failed' | 'expired' | 'cancelled';

export interface PaymentOrder {
  id: UUID;
  branch_id: UUID;
  student_id: UUID;
  session_id: UUID;
  gateway_id?: UUID;
  provider: string;
  provider_order_id?: string;
  amount: Money;
  allocations?: PaymentOrderAllocation[];
  status: PaymentOrderStatus;
  failure_reason?: string;
  payment_id?: UUID;
  receipt_no?: string;
  created_at: Timestamp;
  paid_at?: Timestamp;
}

export interface PaymentOrderAllocation {
  invoice_id: UUID;
  amount: Money;
}

/** What the browser needs to open a gateway's payment sheet. */
export interface Checkout {
  order: PaymentOrder;
  provider: string;
  key_id: string;
  /** Paise. Gateway SDKs expect the minor unit, and converting in the client is
   *  where float error would creep back in. */
  amount_paise: number;
  currency: string;
  is_test: boolean;
  student_name: string;
  school_name?: string;
  /** Echoed back by the gateway so a callback can be attributed. */
  order_ref: string;
}

export interface CreateOrderRequest {
  student_id: UUID;
  amount: Money;
  allocations?: PaymentOrderAllocation[];
}

/** One gateway delivery, including the rejected ones — which are the point. */
export interface WebhookEvent {
  id: UUID;
  provider: string;
  event_id: string;
  event_type: string;
  order_id?: UUID;
  signature_ok: boolean;
  status: 'received' | 'processed' | 'duplicate' | 'ignored' | 'rejected' | 'failed';
  error?: string;
  received_at: Timestamp;
}
