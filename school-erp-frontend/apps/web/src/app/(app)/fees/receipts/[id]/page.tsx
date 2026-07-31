'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useParams } from 'next/navigation';
import { useState } from 'react';
import { formatMoney, toPaise } from '@erp/types';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * One receipt, as a parent would be handed it.
 *
 * A cancelled receipt is still shown, marked cancelled, rather than removed —
 * the database refuses to delete it and so does this screen. A gap in a numbered
 * sequence is what an auditor reads as concealment.
 */
export default function ReceiptPage() {
  const params = useParams<{ id: string }>();
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [error, setError] = useState<string | null>(null);

  const receipt = useQuery({
    queryKey: ['receipt', params.id],
    queryFn: () => api.fees.receipt(params.id),
  });

  const cancel = useMutation({
    mutationFn: (reason: string) => api.fees.cancelReceipt(params.id, reason),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['receipt', params.id] });
      void queryClient.invalidateQueries({ queryKey: ['fee-account'] });
      void queryClient.invalidateQueries({ queryKey: ['fee-dues'] });
      setError(null);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not cancel the receipt'),
  });

  if (!can('fee.read')) return <EmptyState title="You do not have access to fees" />;
  if (receipt.isLoading) return <EmptyState title="Loading…" />;
  if (!receipt.data) return <EmptyState title="Receipt not found" />;

  const p = receipt.data;
  const cancelled = p.status === 'cancelled';

  return (
    <>
      <PageHeader
        title={`Receipt ${p.receipt_no}`}
        action={
          <div className="flex gap-2 print:hidden">
            <Button type="button" variant="ghost" onClick={() => window.print()}>
              Print
            </Button>
            {can('fee.collect') && !cancelled && (
              <Button
                type="button"
                variant="ghost"
                loading={cancel.isPending}
                onClick={() => {
                  const reason = prompt(
                    'Why is this receipt being cancelled? The reversal is permanent and stays on the record.',
                  );
                  if (reason && reason.trim().length >= 3) cancel.mutate(reason.trim());
                }}
              >
                Cancel receipt
              </Button>
            )}
          </div>
        }
      />

      {cancelled && (
        <Card className="mb-4 border-red-500">
          <p className="text-sm">
            <strong>This receipt was cancelled.</strong> {p.cancelled_reason}
          </p>
          <p className="mt-1 text-xs text-[var(--text-muted)]">
            The original posting has been reversed. Both entries remain in the ledger.
          </p>
        </Card>
      )}

      <Card className="mb-4">
        <div className="flex flex-wrap justify-between gap-6 text-sm">
          <div>
            <span className="text-[var(--text-muted)]">Received from</span>
            <p className="font-medium">{p.student_name}</p>
            <p className="text-[var(--text-muted)]">
              {p.admission_no}
              {p.class_name ? ` · ${p.class_name}` : ''}
            </p>
          </div>
          <div>
            <span className="text-[var(--text-muted)]">Date</span>
            <p className="font-medium">{p.receipt_date}</p>
          </div>
          <div>
            <span className="text-[var(--text-muted)]">Method</span>
            <p className="font-medium">{p.mode_name}</p>
            {p.reference && <p className="text-[var(--text-muted)]">Ref {p.reference}</p>}
          </div>
          <div>
            <span className="text-[var(--text-muted)]">Amount</span>
            <p className="text-lg font-medium tabular-nums">{formatMoney(p.amount)}</p>
          </div>
        </div>
        {p.remarks && <p className="mt-4 text-sm text-[var(--text-muted)]">{p.remarks}</p>}
      </Card>

      <Card>
        <h2 className="mb-3 font-medium">What this paid</h2>
        {(p.allocations ?? []).length === 0 ? (
          <p className="text-sm text-[var(--text-muted)]">
            Held entirely as an advance against future instalments.
          </p>
        ) : (
          <table className="w-full text-sm">
            <tbody>
              {(p.allocations ?? []).map((a) => (
                <tr key={a.invoice_id} className="border-t border-[var(--border)]">
                  <td className="py-2">{a.term_name}</td>
                  <td className="text-right tabular-nums">{formatMoney(a.amount)}</td>
                </tr>
              ))}
              {toPaise(p.advance) > 0 && (
                <tr className="border-t border-[var(--border)]">
                  <td className="py-2 text-[var(--text-muted)]">
                    Advance, held against future instalments
                  </td>
                  <td className="text-right tabular-nums">{formatMoney(p.advance)}</td>
                </tr>
              )}
            </tbody>
          </table>
        )}
        {error && (
          <p role="alert" className="mt-3 text-sm text-red-500">
            {error}
          </p>
        )}
      </Card>
    </>
  );
}
