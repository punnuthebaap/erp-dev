'use client';

import { useMutation, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { formatMoney, toPaise, type StudentAccount, type UUID } from '@erp/types';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * A parent's own view of fees.
 *
 * Deliberately a different screen from `/fees/dues`, not a filtered version of
 * it. The office needs a register across families; a parent needs one question
 * answered — what do I owe, and can I pay it now. Same data, same ledger,
 * opposite shape.
 *
 * `GET /students` already narrows to a parent's own children server-side
 * ('own' scope), so there is no "whose children are these" question to ask here.
 */
export default function MyFeesPage() {
  const { can } = useSession();

  const children = useQuery({
    queryKey: ['my-children'],
    queryFn: () => api.students.list({ per_page: 20 }),
  });

  if (!can('fee.read')) return <EmptyState title="Fees are not shared with this account" />;
  if (children.isLoading) return <EmptyState title="Loading…" />;

  const kids = children.data?.data ?? [];
  if (kids.length === 0) {
    return (
      <EmptyState
        title="No students linked to this account"
        hint="If this is wrong, the school office can link your child to your login."
      />
    );
  }

  return (
    <>
      <PageHeader title="Fees" />
      {kids.map((s) => (
        <ChildFees
          key={s.id}
          studentId={s.id}
          name={`${s.first_name} ${s.last_name ?? ''}`.trim()}
        />
      ))}
    </>
  );
}

function ChildFees({ studentId, name }: { studentId: UUID; name: string }) {
  const account = useQuery({
    queryKey: ['fee-account', studentId],
    queryFn: () => api.fees.account(studentId),
  });

  if (account.isLoading) {
    return (
      <Card className="mb-4">
        <p className="text-sm text-[var(--text-muted)]">Loading {name}…</p>
      </Card>
    );
  }
  if (!account.data) return null;

  return <AccountCard account={account.data} name={name} />;
}

function AccountCard({ account, name }: { account: StudentAccount; name: string }) {
  const outstanding = toPaise(account.outstanding);
  const advance = toPaise(account.advance);

  const due = account.invoices.filter((i) => i.status === 'issued' && toPaise(i.outstanding) > 0);
  const receipts = account.payments.filter((p) => p.status === 'posted');

  return (
    <Card className="mb-6">
      <div className="flex flex-wrap items-baseline justify-between gap-4">
        <div>
          <h2 className="text-lg font-medium">{name}</h2>
          <p className="text-sm text-[var(--text-muted)]">
            {account.admission_no}
            {account.class_name ? ` · ${account.class_name}` : ''}
          </p>
        </div>
        <div className="text-right">
          <span className="text-sm text-[var(--text-muted)]">
            {outstanding > 0 ? 'Outstanding' : advance > 0 ? 'Paid in advance' : 'Fully paid'}
          </span>
          <p className="text-2xl font-medium tabular-nums">
            {outstanding > 0
              ? formatMoney(account.outstanding)
              : advance > 0
                ? formatMoney(account.advance)
                : formatMoney('0.00')}
          </p>
        </div>
      </div>

      {due.length > 0 ? (
        <>
          <table className="mt-5 w-full text-sm">
            <thead className="text-left text-[var(--text-muted)]">
              <tr>
                <th className="py-2">Instalment</th>
                <th>Due by</th>
                <th className="text-right">Amount</th>
              </tr>
            </thead>
            <tbody>
              {due.map((i) => (
                <tr key={i.id} className="border-t border-[var(--border)]">
                  <td className="py-2 font-medium">{i.term_name}</td>
                  <td>
                    {i.due_date}
                    {i.is_overdue && (
                      <span className="ml-2 text-xs text-red-500">
                        {i.days_past_due} days late
                        {i.late_fee_estimated && toPaise(i.late_fee_estimated) > 0
                          ? ` · a late fee of about ${formatMoney(i.late_fee_estimated)} may apply`
                          : ''}
                      </span>
                    )}
                  </td>
                  <td className="text-right tabular-nums">{formatMoney(i.outstanding)}</td>
                </tr>
              ))}
            </tbody>
          </table>

          <PayNow account={account} />

          {!account.allow_part_payment && (
            <p className="mt-2 text-xs text-[var(--text-muted)]">
              This school asks for each instalment to be paid in full.
            </p>
          )}
        </>
      ) : (
        <p className="mt-4 text-sm text-[var(--text-muted)]">
          Nothing is outstanding right now.
          {advance > 0 && ' The school is holding the amount above against future instalments.'}
        </p>
      )}

      {receipts.length > 0 && (
        <div className="mt-6">
          <h3 className="mb-2 text-sm font-medium">Receipts</h3>
          <ul className="flex flex-col gap-1 text-sm">
            {receipts.slice(0, 5).map((p) => (
              <li key={p.id} className="flex justify-between gap-4">
                <a className="text-brand-600 underline" href={`/fees/receipts/${p.id}`}>
                  {p.receipt_no}
                </a>
                <span className="text-[var(--text-muted)]">
                  {p.receipt_date} · {p.mode_name}
                </span>
                <span className="tabular-nums">{formatMoney(p.amount)}</span>
              </li>
            ))}
          </ul>
          <a
            className="mt-2 inline-block text-sm text-brand-600 underline"
            href={`/fees/passbook/${account.student_id}`}
          >
            Full statement
          </a>
        </div>
      )}
    </Card>
  );
}

/**
 * The pay button.
 *
 * Hidden entirely when the school has not switched a gateway on — `createOrder`
 * answers 409 `no_gateway` in that case, and offering a button that always fails
 * is worse than offering none. So the button is rendered optimistically and the
 * one error it can produce is handled as "not available" rather than as a fault.
 */
function PayNow({ account }: { account: StudentAccount }) {
  const [amount, setAmount] = useState(account.outstanding);
  const [error, setError] = useState<string | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [checkout, setCheckout] = useState<{ ref: string; paise: number; test: boolean } | null>(
    null,
  );

  const start = useMutation({
    mutationFn: () => api.payments.createOrder({ student_id: account.student_id, amount }),
    onSuccess: (c) => {
      setError(null);
      setCheckout({ ref: c.order_ref, paise: c.amount_paise, test: c.is_test });
    },
    onError: (e) => {
      const message = e instanceof Error ? e.message : 'Could not start the payment';
      // A school with no gateway configured is not an error the parent can act
      // on; it just means online payment is not offered here.
      if (/gateway|not set up/i.test(message)) setUnavailable(true);
      else setError(message);
    },
  });

  if (unavailable) {
    return (
      <p className="mt-4 text-sm text-[var(--text-muted)]">
        Online payment is not set up for this school yet — please pay at the school office.
      </p>
    );
  }

  if (checkout) {
    return (
      <div className="mt-4 rounded-lg border border-[var(--border)] p-4">
        <p className="text-sm">
          Payment of <strong className="tabular-nums">{formatMoney(amount)}</strong> started.
          {checkout.test && (
            <span className="ml-2 rounded bg-amber-500/15 px-1.5 py-0.5 text-xs text-amber-600">
              test mode
            </span>
          )}
        </p>
        {/*
          The gateway's own checkout sheet opens from here. It is deliberately not
          wired to a specific SDK in this build: the reference below is what the
          gateway echoes back, and the receipt is issued by the webhook — not by
          this page, and not by the browser returning. A parent whose phone dies
          on the payment page still gets their receipt.
        */}
        <p className="mt-2 text-xs text-[var(--text-muted)]">
          Reference <code>{checkout.ref}</code>. Your receipt is issued when the payment is
          confirmed by the bank, so it will appear here even if you close this page.
        </p>
      </div>
    );
  }

  return (
    <div className="mt-4 flex flex-wrap items-end gap-3">
      <div className="flex flex-col gap-1.5">
        <label htmlFor="pay-amount" className="text-sm font-medium">
          Amount to pay
        </label>
        <input
          id="pay-amount"
          className="w-40 rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm tabular-nums"
          inputMode="decimal"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
          disabled={!account.allow_part_payment}
        />
      </div>
      <Button type="button" loading={start.isPending} onClick={() => start.mutate()}>
        Pay online
      </Button>
      {error && (
        <p role="alert" className="w-full text-sm text-red-500">
          {error}
        </p>
      )}
    </div>
  );
}
