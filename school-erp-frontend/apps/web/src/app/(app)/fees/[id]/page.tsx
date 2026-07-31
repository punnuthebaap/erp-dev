'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useParams, useRouter } from 'next/navigation';
import { useEffect, useState } from 'react';
import { formatMoney, type FeeItemRequest } from '@erp/types';
import { BranchSelect } from '@/components/branch-select';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * One fee structure: its lines, publishing, and copying.
 *
 * Publishing is the irreversible bit. Once a structure is published its amounts
 * are frozen, because invoices have been raised against them and a parent may
 * already hold a printed receipt — so the editor disappears and the only way
 * forward is a new structure.
 */
export default function StructurePage() {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const { can } = useSession();
  const queryClient = useQueryClient();
  const canManage = can('fee.manage');

  const [rows, setRows] = useState<FeeItemRequest[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [copyOpen, setCopyOpen] = useState(false);
  const [copyBranch, setCopyBranch] = useState('');

  const structure = useQuery({
    queryKey: ['fee-structure', params.id],
    queryFn: () => api.fees.getStructure(params.id),
  });
  const terms = useQuery({ queryKey: ['fee-terms'], queryFn: () => api.fees.listTerms() });
  const heads = useQuery({ queryKey: ['fee-heads'], queryFn: () => api.fees.listHeads() });

  // Seed the editor from the server exactly once per load, so typing is not
  // overwritten every time the query refetches in the background.
  useEffect(() => {
    if (structure.data && rows.length === 0) {
      setRows(
        (structure.data.items ?? []).map((i) => ({
          fee_head_id: i.fee_head_id,
          term_id: i.term_id,
          amount: i.amount,
        })),
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [structure.data]);

  const save = useMutation({
    mutationFn: () => api.fees.updateItems(params.id, rows),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['fee-structure', params.id] });
      void queryClient.invalidateQueries({ queryKey: ['fee-structures'] });
      setError(null);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not save'),
  });

  const publish = useMutation({
    mutationFn: () => api.fees.publishStructure(params.id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['fee-structure', params.id] });
      void queryClient.invalidateQueries({ queryKey: ['fee-structures'] });
      setError(null);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not publish'),
  });

  const copy = useMutation({
    mutationFn: (form: FormData) =>
      api.fees.copyStructure(params.id, {
        name: String(form.get('name') ?? ''),
        branch_id: copyBranch || undefined,
        adjust_percent: String(form.get('adjust_percent') ?? '') || undefined,
      }),
    onSuccess: (created) => {
      void queryClient.invalidateQueries({ queryKey: ['fee-structures'] });
      setCopyOpen(false);
      router.push(`/fees/${created.id}`);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not copy'),
  });

  if (!can('fee.read')) return <EmptyState title="You do not have access to fees" />;
  if (structure.isLoading) return <EmptyState title="Loading…" />;
  if (!structure.data) return <EmptyState title="Fee structure not found" />;

  const s = structure.data;
  const termList = terms.data ?? [];
  const headList = heads.data ?? [];
  const editable = canManage && !s.is_published;

  return (
    <>
      <PageHeader
        title={s.name}
        action={
          canManage && (
            <div className="flex gap-2">
              <Button type="button" variant="ghost" onClick={() => setCopyOpen((v) => !v)}>
                Copy
              </Button>
              {!s.is_published && (
                <Button
                  type="button"
                  loading={publish.isPending}
                  onClick={() => {
                    if (
                      confirm(
                        'Publishing freezes these amounts permanently. Invoices will be raised against them and they can never be edited again. Continue?',
                      )
                    ) {
                      publish.mutate();
                    }
                  }}
                >
                  Publish
                </Button>
              )}
            </div>
          )
        }
      />

      <Card className="mb-4">
        <div className="flex flex-wrap gap-6 text-sm">
          <div>
            <span className="text-[var(--text-muted)]">Class</span>
            <p className="font-medium">{s.class_name || 'Any class'}</p>
          </div>
          <div>
            <span className="text-[var(--text-muted)]">Annual total</span>
            <p className="font-medium tabular-nums">{formatMoney(s.annual_total)}</p>
          </div>
          <div>
            <span className="text-[var(--text-muted)]">Status</span>
            <p className="font-medium">
              {s.is_published ? (
                <span className="text-green-600">Published — frozen</span>
              ) : (
                'Draft'
              )}
            </p>
          </div>
        </div>
        {s.is_published && (
          <p className="mt-3 text-sm text-[var(--text-muted)]">
            These amounts can no longer change. Invoices have been raised against them, so a
            revision means creating a new structure — use <strong>Copy</strong> and adjust it.
          </p>
        )}
      </Card>

      {copyOpen && canManage && (
        <Card className="mb-4">
          <h2 className="font-medium">Copy this structure</h2>
          <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
            Clone it to another branch of this school, or make a variant here. The copy starts as a
            draft so you can adjust it before publishing.
          </p>
          <form
            className="grid gap-4 sm:grid-cols-3"
            onSubmit={(e) => {
              e.preventDefault();
              copy.mutate(new FormData(e.currentTarget));
            }}
          >
            <Field label="New name" name="name" required defaultValue={`${s.name} (copy)`} />
            <Field
              label="Adjust by %"
              name="adjust_percent"
              placeholder="110 = +10%"
              inputMode="decimal"
            />
            <BranchSelect value={copyBranch} onChange={setCopyBranch} label="Copy to branch" />
            <Button type="submit" loading={copy.isPending} className="self-end">
              Create copy
            </Button>
          </form>
        </Card>
      )}

      <Card>
        <div className="mb-3 flex items-center justify-between">
          <h2 className="font-medium">Fee lines</h2>
          {editable && (
            <Button
              type="button"
              variant="ghost"
              onClick={() =>
                setRows((r) => [
                  ...r,
                  {
                    fee_head_id: headList[0]?.id ?? '',
                    term_id: termList[0]?.id ?? '',
                    amount: '0.00',
                  },
                ])
              }
            >
              Add a line
            </Button>
          )}
        </div>

        {!editable ? (
          <table className="w-full text-sm">
            <thead className="text-left text-[var(--text-muted)]">
              <tr>
                <th className="py-2">Head</th>
                <th>Term</th>
                <th className="text-right">Amount</th>
              </tr>
            </thead>
            <tbody>
              {(s.items ?? []).map((i) => (
                <tr key={i.id} className="border-t border-[var(--border)]">
                  <td className="py-2 font-medium">{i.head_name}</td>
                  <td>{i.term_name}</td>
                  <td className="text-right tabular-nums">{formatMoney(i.amount)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <div className="flex flex-col gap-2">
            {rows.map((row, i) => (
              <div key={i} className="grid gap-2 sm:grid-cols-[2fr_2fr_1fr_auto]">
                <select
                  className="rounded-md border border-[var(--border)] bg-[var(--surface)] px-2 py-2 text-sm"
                  value={row.fee_head_id}
                  onChange={(e) =>
                    setRows((r) =>
                      r.map((x, j) => (j === i ? { ...x, fee_head_id: e.target.value } : x)),
                    )
                  }
                >
                  {headList.map((h) => (
                    <option key={h.id} value={h.id}>
                      {h.name}
                    </option>
                  ))}
                </select>
                <select
                  className="rounded-md border border-[var(--border)] bg-[var(--surface)] px-2 py-2 text-sm"
                  value={row.term_id}
                  onChange={(e) =>
                    setRows((r) =>
                      r.map((x, j) => (j === i ? { ...x, term_id: e.target.value } : x)),
                    )
                  }
                >
                  {termList.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.name}
                    </option>
                  ))}
                </select>
                <input
                  className="rounded-md border border-[var(--border)] bg-[var(--surface)] px-2 py-2 text-sm"
                  inputMode="decimal"
                  value={row.amount}
                  onChange={(e) =>
                    setRows((r) =>
                      r.map((x, j) => (j === i ? { ...x, amount: e.target.value } : x)),
                    )
                  }
                />
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setRows((r) => r.filter((_, j) => j !== i))}
                >
                  Remove
                </Button>
              </div>
            ))}

            {error && (
              <p role="alert" className="text-sm text-red-500">
                {error}
              </p>
            )}

            <Button
              type="button"
              loading={save.isPending}
              className="mt-2 self-start"
              onClick={() => save.mutate()}
            >
              Save lines
            </Button>
          </div>
        )}
      </Card>
    </>
  );
}
