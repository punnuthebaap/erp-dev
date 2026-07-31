'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { formatMoney } from '@erp/types';
import { BranchSelect } from '@/components/branch-select';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * Who is behind on fees, and for how long.
 *
 * This is the screen the office works from when it makes calls, which is why the
 * guardian's phone number is on the row rather than two clicks away.
 */
export default function DuesPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [termId, setTermId] = useState('');
  const [classId, setClassId] = useState('');
  const [branchId, setBranchId] = useState('');
  const [overdueOnly, setOverdueOnly] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<string | null>(null);

  const terms = useQuery({ queryKey: ['fee-terms'], queryFn: () => api.fees.listTerms() });
  const classes = useQuery({ queryKey: ['classes'], queryFn: () => api.academics.listClasses() });

  const dues = useQuery({
    queryKey: ['fee-dues', { termId, classId, branchId, overdueOnly }],
    queryFn: () =>
      api.fees.dues({
        term_id: termId || undefined,
        class_id: classId || undefined,
        branch_id: branchId || undefined,
        overdue: overdueOnly || undefined,
      }),
  });

  // Raising bills is separate from chasing them, and gated separately: an
  // accountant chases, only fee.manage decides what is owed.
  const generate = useMutation({
    mutationFn: (dryRun: boolean) =>
      api.fees.generateInvoices({
        term_id: termId,
        branch_id: branchId || undefined,
        class_id: classId || undefined,
        dry_run: dryRun,
      }),
    onSuccess: (r) => {
      setError(null);
      setResult(
        r.dry_run
          ? `Would raise ${r.issued} invoice(s) totalling ${formatMoney(r.total_billed)}.` +
              (r.skipped ? ` ${r.skipped} already invoiced.` : '') +
              (r.unpublished
                ? ` ${r.unpublished} on an unpublished structure: ${(r.unpublished_structures ?? []).join(', ')}.`
                : '')
          : `Raised ${r.issued} invoice(s) totalling ${formatMoney(r.total_billed)}.` +
              (r.skipped ? ` ${r.skipped} already had one.` : ''),
      );
      if (!r.dry_run) void queryClient.invalidateQueries({ queryKey: ['fee-dues'] });
    },
    onError: (e) => {
      setResult(null);
      setError(e instanceof Error ? e.message : 'Could not raise invoices');
    },
  });

  if (!can('fee.read')) return <EmptyState title="You do not have access to fees" />;

  const rows = dues.data?.rows ?? [];

  return (
    <>
      <PageHeader title="Fees due" />

      <Card className="mb-4">
        <div className="grid gap-4 sm:grid-cols-4">
          <Select label="Instalment" value={termId} onChange={setTermId} placeholder="Every term">
            {(terms.data ?? []).map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </Select>
          <Select label="Class" value={classId} onChange={setClassId} placeholder="Every class">
            {(classes.data ?? []).map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
          <BranchSelect value={branchId} onChange={setBranchId} label="Branch" />
          <label className="flex items-end gap-2 pb-2 text-sm">
            <input
              type="checkbox"
              checked={overdueOnly}
              onChange={(e) => setOverdueOnly(e.target.checked)}
            />
            Past the due date only
          </label>
        </div>
      </Card>

      {can('fee.manage') && (
        <Card className="mb-4">
          <h2 className="font-medium">Raise invoices</h2>
          <p className="mt-1 mb-3 text-sm text-[var(--text-muted)]">
            Bills the instalment selected above for everyone in scope who is on a published fee
            structure. Running it twice raises nothing the second time, so a dry run first is safe
            and so is a repeat.
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              variant="ghost"
              disabled={!termId}
              loading={generate.isPending && generate.variables === true}
              onClick={() => generate.mutate(true)}
            >
              Dry run
            </Button>
            <Button
              type="button"
              disabled={!termId}
              loading={generate.isPending && generate.variables === false}
              onClick={() => {
                if (confirm('Raise invoices for this instalment? Each one posts to the ledger.')) {
                  generate.mutate(false);
                }
              }}
            >
              Raise invoices
            </Button>
          </div>
          {!termId && (
            <p className="mt-2 text-xs text-[var(--text-muted)]">
              Choose an instalment above first.
            </p>
          )}
          {result && <p className="mt-3 text-sm text-green-600">{result}</p>}
          {error && (
            <p role="alert" className="mt-3 text-sm text-red-500">
              {error}
            </p>
          )}
        </Card>
      )}

      <Card>
        <div className="mb-3 flex flex-wrap items-baseline justify-between gap-4">
          <h2 className="font-medium">
            {dues.data?.total ?? 0} student{dues.data?.total === 1 ? '' : 's'} with dues
          </h2>
          {dues.data && (
            <p className="text-sm tabular-nums">
              Outstanding <strong>{formatMoney(dues.data.outstanding)}</strong> of{' '}
              {formatMoney(dues.data.billed)}
            </p>
          )}
        </div>

        {dues.isLoading ? (
          <p className="text-sm text-[var(--text-muted)]">Loading…</p>
        ) : rows.length === 0 ? (
          <p className="text-sm text-[var(--text-muted)]">
            Nothing outstanding. Either everyone has paid, or the instalment has not been invoiced
            yet.
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-[var(--text-muted)]">
                <tr>
                  <th className="py-2">Student</th>
                  <th>Class</th>
                  <th>Contact</th>
                  <th>Oldest due</th>
                  <th className="text-right">Outstanding</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.student_id} className="border-t border-[var(--border)]">
                    <td className="py-2">
                      <span className="font-medium">{r.student_name}</span>
                      <span className="block text-xs text-[var(--text-muted)]">
                        {r.admission_no}
                      </span>
                    </td>
                    <td>
                      {r.class_name}
                      {r.section_name ? ` · ${r.section_name}` : ''}
                    </td>
                    <td>
                      {r.guardian_phone ? (
                        <a className="text-brand-600 underline" href={`tel:${r.guardian_phone}`}>
                          {r.guardian_phone}
                        </a>
                      ) : (
                        <span className="text-[var(--text-muted)]">—</span>
                      )}
                    </td>
                    <td>
                      {r.oldest_due_date}
                      {!!r.days_past_due && r.days_past_due > 0 && (
                        <span className="block text-xs text-red-500">
                          {r.days_past_due} days late
                        </span>
                      )}
                    </td>
                    <td className="text-right font-medium tabular-nums">
                      {formatMoney(r.outstanding)}
                    </td>
                    <td className="text-right">
                      {can('fee.collect') && (
                        <a className="text-brand-600 underline" href="/fees/collect">
                          Collect
                        </a>
                      )}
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

function Select({
  label,
  value,
  onChange,
  placeholder,
  children,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <label className="text-sm font-medium">{label}</label>
      <select
        className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">{placeholder}</option>
        {children}
      </select>
    </div>
  );
}
