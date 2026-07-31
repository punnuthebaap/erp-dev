'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import {
  formatMoney,
  toPaise,
  type AllocationRequest,
  type Invoice,
  type StudentAccount,
  type UUID,
} from '@erp/types';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * The fee counter.
 *
 * Everything on this screen that could differ between schools is fetched, not
 * coded: the payment methods come from the school's own payment_modes rows, the
 * reference field appears only when that mode says it needs one, and whether a
 * part payment is even allowed comes back on the student's account. A school
 * adding "Paytm QR" tomorrow sees it here without a deploy.
 */
export default function CollectPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();

  const [search, setSearch] = useState('');
  const [studentId, setStudentId] = useState<UUID | null>(null);
  const [modeId, setModeId] = useState('');
  const [amount, setAmount] = useState('');
  const [reference, setReference] = useState('');
  const [remarks, setRemarks] = useState('');
  // Null = settle the oldest instalments first, which is what the counter means
  // by "₹15,000 towards fees". A map = the parent asked for something specific.
  const [manual, setManual] = useState<Record<UUID, string> | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [receipt, setReceipt] = useState<{ no: string; id: UUID } | null>(null);

  const students = useQuery({
    queryKey: ['students', { search }],
    queryFn: () => api.students.list({ search: search || undefined, per_page: 10 }),
    enabled: search.trim().length >= 2,
  });

  const account = useQuery({
    queryKey: ['fee-account', studentId],
    queryFn: () => api.fees.account(studentId!),
    enabled: !!studentId,
  });

  // Only modes a person can actually take at a counter. Online ones are settled
  // by a gateway webhook, so offering them here would record money nobody received.
  const modes = useQuery({
    queryKey: ['payment-modes'],
    queryFn: () => api.fees.listPaymentModes(),
  });
  const counterModes = (modes.data ?? []).filter((m) => !m.is_online);
  const selectedMode = counterModes.find((m) => m.id === modeId);

  const collect = useMutation({
    mutationFn: () => {
      const allocations: AllocationRequest[] | undefined = manual
        ? Object.entries(manual)
            .filter(([, v]) => toPaise(v || '0') > 0)
            .map(([invoice_id, v]) => ({ invoice_id, amount: v }))
        : undefined;
      return api.fees.collect({
        student_id: studentId!,
        payment_mode_id: modeId,
        amount,
        reference: reference || undefined,
        remarks: remarks || undefined,
        allocations,
      });
    },
    onSuccess: (payment) => {
      setReceipt({ no: payment.receipt_no, id: payment.id });
      setAmount('');
      setReference('');
      setRemarks('');
      setManual(null);
      setError(null);
      void queryClient.invalidateQueries({ queryKey: ['fee-account', studentId] });
      void queryClient.invalidateQueries({ queryKey: ['fee-dues'] });
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not record the payment'),
  });

  if (!can('fee.collect')) {
    return <EmptyState title="You do not have permission to collect fees" />;
  }

  const acc = account.data;
  const due =
    acc?.invoices.filter((i) => i.status === 'issued' && toPaise(i.outstanding) > 0) ?? [];

  return (
    <>
      <PageHeader title="Collect fees" />

      {receipt && (
        <Card className="mb-4 border-green-600">
          <p className="text-sm">
            Receipt <strong className="tabular-nums">{receipt.no}</strong> recorded.
          </p>
          <a
            className="mt-2 inline-block text-sm text-brand-600 underline"
            href={`/fees/receipts/${receipt.id}`}
          >
            Open the receipt
          </a>
        </Card>
      )}

      <Card className="mb-4">
        <Field
          label="Find a student"
          name="search"
          value={search}
          placeholder="Name or admission number"
          onChange={(e) => {
            setSearch(e.target.value);
            setStudentId(null);
            setReceipt(null);
          }}
        />
        {students.data && search.trim().length >= 2 && !studentId && (
          <ul className="mt-3 flex flex-col gap-1">
            {students.data.data.length === 0 && (
              <li className="text-sm text-[var(--text-muted)]">No student matches that.</li>
            )}
            {students.data.data.map((s) => (
              <li key={s.id}>
                <button
                  type="button"
                  className="w-full rounded-md px-2 py-1.5 text-left text-sm hover:bg-[var(--surface-raised)]"
                  onClick={() => {
                    setStudentId(s.id);
                    setManual(null);
                    setReceipt(null);
                  }}
                >
                  <span className="font-medium">
                    {s.first_name} {s.last_name}
                  </span>{' '}
                  <span className="text-[var(--text-muted)]">
                    · {s.admission_no}
                    {s.class ? ` · ${s.class}` : ''}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </Card>

      {account.isLoading && <EmptyState title="Loading the account…" />}

      {acc && (
        <>
          <AccountSummary account={acc} />

          <Card className="mb-4">
            <h2 className="mb-3 font-medium">Outstanding</h2>
            {due.length === 0 ? (
              <p className="text-sm text-[var(--text-muted)]">
                Nothing outstanding. Anything collected now is held as an advance against future
                terms.
              </p>
            ) : (
              <table className="w-full text-sm">
                <thead className="text-left text-[var(--text-muted)]">
                  <tr>
                    <th className="py-2">Instalment</th>
                    <th>Due</th>
                    <th className="text-right">Outstanding</th>
                    {manual && <th className="text-right">Allocate</th>}
                  </tr>
                </thead>
                <tbody>
                  {due.map((i) => (
                    <DueRow
                      key={i.id}
                      invoice={i}
                      manual={manual}
                      onAllocate={(v) => setManual((m) => ({ ...(m ?? {}), [i.id]: v }))}
                    />
                  ))}
                </tbody>
              </table>
            )}

            {due.length > 0 && (
              <button
                type="button"
                className="mt-3 text-sm text-brand-600 underline"
                onClick={() => setManual((m) => (m ? null : {}))}
              >
                {manual
                  ? 'Settle the oldest instalments first instead'
                  : 'Choose which instalments this pays'}
              </button>
            )}
            {!acc.allow_out_of_order && manual && (
              <p className="mt-2 text-xs text-[var(--text-muted)]">
                This school requires instalments to be paid in order, so an earlier unpaid term must
                be cleared by this payment too.
              </p>
            )}
            {!acc.allow_part_payment && (
              <p className="mt-2 text-xs text-[var(--text-muted)]">
                This school does not accept part payments — each instalment must be paid in full.
              </p>
            )}
          </Card>

          <Card>
            <h2 className="mb-3 font-medium">Record a payment</h2>
            <form
              className="grid gap-4 sm:grid-cols-2"
              onSubmit={(e) => {
                e.preventDefault();
                collect.mutate();
              }}
            >
              <div className="flex flex-col gap-1.5">
                <label htmlFor="mode" className="text-sm font-medium">
                  Payment method
                </label>
                <select
                  id="mode"
                  required
                  className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
                  value={modeId}
                  onChange={(e) => setModeId(e.target.value)}
                >
                  <option value="">Choose…</option>
                  {counterModes.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                    </option>
                  ))}
                </select>
              </div>

              <Field
                label="Amount"
                name="amount"
                required
                inputMode="decimal"
                placeholder="0.00"
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
              />

              {/* Shown only when the school's own configuration says this method
                  needs one — not from a list of mode codes in the UI. */}
              {selectedMode?.requires_reference && (
                <Field
                  label={`${selectedMode.name} reference`}
                  name="reference"
                  required
                  value={reference}
                  hint="Cheque number, UPI reference or transaction id"
                  onChange={(e) => setReference(e.target.value)}
                />
              )}

              <Field
                label="Remarks"
                name="remarks"
                value={remarks}
                onChange={(e) => setRemarks(e.target.value)}
              />

              {error && (
                <p role="alert" className="text-sm text-red-500 sm:col-span-2">
                  {error}
                </p>
              )}

              <div className="sm:col-span-2">
                <Button type="submit" loading={collect.isPending}>
                  Record payment and issue receipt
                </Button>
              </div>
            </form>
          </Card>
        </>
      )}
    </>
  );
}

function DueRow({
  invoice,
  manual,
  onAllocate,
}: {
  invoice: Invoice;
  manual: Record<UUID, string> | null;
  onAllocate: (value: string) => void;
}) {
  return (
    <tr className="border-t border-[var(--border)]">
      <td className="py-2 font-medium">{invoice.term_name}</td>
      <td>
        {invoice.due_date}
        {invoice.is_overdue && (
          <span className="ml-2 text-xs text-red-500">
            {invoice.days_past_due} days late
            {invoice.late_fee_estimated && toPaise(invoice.late_fee_estimated) > 0
              ? ` · late fee ~${formatMoney(invoice.late_fee_estimated)}`
              : ''}
          </span>
        )}
      </td>
      <td className="text-right tabular-nums">{formatMoney(invoice.outstanding)}</td>
      {manual && (
        <td className="text-right">
          <input
            className="w-28 rounded-md border border-[var(--border)] bg-[var(--surface)] px-2 py-1 text-right text-sm"
            inputMode="decimal"
            placeholder="0.00"
            value={manual[invoice.id] ?? ''}
            onChange={(e) => onAllocate(e.target.value)}
          />
        </td>
      )}
    </tr>
  );
}

function AccountSummary({ account }: { account: StudentAccount }) {
  const advance = toPaise(account.advance);
  return (
    <Card className="mb-4">
      <div className="flex flex-wrap items-baseline justify-between gap-4">
        <div>
          <h2 className="font-medium">{account.student_name}</h2>
          <p className="text-sm text-[var(--text-muted)]">
            {account.admission_no}
            {account.class_name ? ` · ${account.class_name}` : ''}
          </p>
        </div>
        <a
          className="text-sm text-brand-600 underline"
          href={`/fees/passbook/${account.student_id}`}
        >
          Passbook
        </a>
      </div>
      <div className="mt-4 flex flex-wrap gap-6 text-sm">
        <Stat label="Billed" value={formatMoney(account.billed)} />
        <Stat label="Paid" value={formatMoney(account.paid)} />
        <Stat label="Outstanding" value={formatMoney(account.outstanding)} emphasis />
        {advance > 0 && <Stat label="Advance held" value={formatMoney(account.advance)} />}
      </div>
    </Card>
  );
}

function Stat({ label, value, emphasis }: { label: string; value: string; emphasis?: boolean }) {
  return (
    <div>
      <span className="text-[var(--text-muted)]">{label}</span>
      <p className={`font-medium tabular-nums ${emphasis ? 'text-lg' : ''}`}>{value}</p>
    </div>
  );
}
