'use client';

import { useQuery } from '@tanstack/react-query';
import { useParams } from 'next/navigation';
import { formatMoney, toPaise } from '@erp/types';
import { Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * A student's fee account, in order.
 *
 * Read straight out of the ledger rather than assembled from invoices and
 * receipts, so it cannot disagree with the books. A negative balance means the
 * school is holding an advance, not that the parent owes a negative amount.
 */
export default function PassbookPage() {
  const params = useParams<{ id: string }>();
  const { can } = useSession();

  const passbook = useQuery({
    queryKey: ['passbook', params.id],
    queryFn: () => api.fees.passbook(params.id),
  });

  if (!can('fee.read')) return <EmptyState title="You do not have access to fees" />;
  if (passbook.isLoading) return <EmptyState title="Loading…" />;
  if (!passbook.data) return <EmptyState title="Nothing to show" />;

  const pb = passbook.data;
  const balance = toPaise(pb.balance);

  return (
    <>
      <PageHeader title={`${pb.student_name} — fee passbook`} />

      <Card className="mb-4">
        <div className="flex flex-wrap gap-6 text-sm">
          <Stat label="Admission no." value={pb.admission_no} />
          <Stat label="Billed" value={formatMoney(pb.total_billed)} />
          <Stat label="Paid" value={formatMoney(pb.total_paid)} />
          <div>
            <span className="text-[var(--text-muted)]">
              {balance < 0 ? 'Advance held' : 'Outstanding'}
            </span>
            <p className="text-lg font-medium tabular-nums">
              {formatMoney(balance < 0 ? pb.balance.replace('-', '') : pb.balance)}
            </p>
          </div>
        </div>
      </Card>

      <Card>
        {pb.entries.length === 0 ? (
          <p className="text-sm text-[var(--text-muted)]">
            Nothing has been billed or paid for this student yet.
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-[var(--text-muted)]">
                <tr>
                  <th className="py-2">Date</th>
                  <th>Particulars</th>
                  <th className="text-right">Charged</th>
                  <th className="text-right">Paid</th>
                  <th className="text-right">Balance</th>
                </tr>
              </thead>
              <tbody>
                {pb.entries.map((e, i) => (
                  <tr key={i} className="border-t border-[var(--border)]">
                    <td className="py-2 whitespace-nowrap">{e.date}</td>
                    <td>
                      {e.receipt_no ? (
                        <a className="text-brand-600 underline" href={`/fees/receipts/${e.ref_id}`}>
                          {e.description}
                        </a>
                      ) : (
                        e.description
                      )}
                    </td>
                    <td className="text-right tabular-nums">
                      {toPaise(e.charge) > 0 ? formatMoney(e.charge) : '—'}
                    </td>
                    <td className="text-right tabular-nums">
                      {toPaise(e.credit) > 0 ? formatMoney(e.credit) : '—'}
                    </td>
                    <td className="text-right font-medium tabular-nums">
                      {formatMoney(e.balance)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <span className="text-[var(--text-muted)]">{label}</span>
      <p className="font-medium tabular-nums">{value}</p>
    </div>
  );
}
