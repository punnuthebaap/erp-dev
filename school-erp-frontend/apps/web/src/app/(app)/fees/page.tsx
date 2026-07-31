'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import Link from 'next/link';
import { useState } from 'react';
import { formatMoney, type FeeItemRequest } from '@erp/types';
import { BranchSelect, useNeedsBranch } from '@/components/branch-select';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

type Tab = 'structures' | 'terms' | 'heads';

/**
 * Fee setup. Three things a school configures for itself, in the order it has to
 * do them: terms (when money is due) → heads (what you charge for) → structures
 * (a named plan combining the two).
 *
 * None of this is hard-coded. A school that charges a "Smart Class Fee" in five
 * monthly instalments adds a head and five terms; nothing here assumes three
 * terms or a fixed list of charges.
 */
export default function FeesPage() {
  const { can } = useSession();
  const [tab, setTab] = useState<Tab>('structures');

  if (!can('fee.read')) return <EmptyState title="You do not have access to fees" />;

  const tabs: { key: Tab; label: string; hint: string }[] = [
    { key: 'structures', label: 'Fee structures', hint: 'Named plans a student is put on' },
    { key: 'terms', label: 'Terms', hint: 'When each instalment is due' },
    { key: 'heads', label: 'Fee heads', hint: 'What the school charges for' },
  ];

  return (
    <>
      <PageHeader title="Fees" />

      <div className="mb-4 grid gap-2 sm:grid-cols-3">
        {tabs.map((t) => (
          <button
            key={t.key}
            type="button"
            onClick={() => setTab(t.key)}
            className={`rounded-lg border p-3 text-left text-sm ${
              tab === t.key
                ? 'border-brand-600 bg-brand-50/50'
                : 'border-[var(--border)] hover:bg-[var(--surface-raised)]'
            }`}
          >
            <span className="font-medium">{t.label}</span>
            <span className="mt-1 block text-xs text-[var(--text-muted)]">{t.hint}</span>
          </button>
        ))}
      </div>

      {tab === 'structures' && <Structures />}
      {tab === 'terms' && <Terms />}
      {tab === 'heads' && <Heads />}
    </>
  );
}

// ─── structures ──────────────────────────────────────────────────────────────

function Structures() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const canManage = can('fee.manage');
  const needsBranch = useNeedsBranch();

  const [branchId, setBranchId] = useState('');
  const [name, setName] = useState('');
  const [classId, setClassId] = useState('');
  const [rows, setRows] = useState<FeeItemRequest[]>([]);
  const [error, setError] = useState<string | null>(null);

  const structures = useQuery({
    queryKey: ['fee-structures'],
    queryFn: () => api.fees.listStructures(),
  });
  const terms = useQuery({ queryKey: ['fee-terms'], queryFn: () => api.fees.listTerms() });
  const heads = useQuery({ queryKey: ['fee-heads'], queryFn: () => api.fees.listHeads() });
  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
    enabled: canManage,
  });

  const create = useMutation({
    mutationFn: () =>
      api.fees.createStructure({
        name,
        branch_id: branchId || undefined,
        class_id: classId || null,
        items: rows.filter((r) => r.fee_head_id && r.term_id && r.amount),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['fee-structures'] });
      setName('');
      setClassId('');
      setRows([]);
      setError(null);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not create the structure'),
  });

  const termList = terms.data ?? [];
  const headList = heads.data ?? [];
  const ready = termList.length > 0 && headList.length > 0;

  return (
    <>
      {canManage && (
        <Card className="mb-4">
          <h2 className="font-medium">New fee structure</h2>
          <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
            A class can have several plans — Regular, RTE, Staff Ward. Which one a student is on is
            a decision about that student.
          </p>

          {!ready ? (
            <EmptyState
              title="Add terms and fee heads first"
              hint="A structure is amounts against terms, so both have to exist before it can be built."
            />
          ) : (
            <form
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                if (needsBranch && !branchId) {
                  setError('Choose which branch this structure belongs to');
                  return;
                }
                create.mutate();
              }}
            >
              <div className="grid gap-4 sm:grid-cols-2">
                <Field
                  label="Name"
                  name="name"
                  required
                  placeholder="Class IX Regular"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
                <label className="flex flex-col gap-1 text-sm">
                  <span className="font-medium">Class</span>
                  <select
                    className="rounded-md border border-[var(--border)] bg-[var(--surface)] px-3 py-2 text-sm"
                    value={classId}
                    onChange={(e) => setClassId(e.target.value)}
                  >
                    <option value="">Any class (a transport or staff-ward plan)</option>
                    {(classes.data ?? []).map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.name}
                      </option>
                    ))}
                  </select>
                </label>
                <BranchSelect value={branchId} onChange={setBranchId} />
              </div>

              <div>
                <div className="mb-2 flex items-center justify-between">
                  <span className="text-sm font-medium">Fee lines</span>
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
                </div>

                {rows.length === 0 && (
                  <p className="text-sm text-[var(--text-muted)]">
                    One line per charge per term — e.g. Tuition in each of three terms, Admission
                    once in Term 1.
                  </p>
                )}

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
                        placeholder="5000.00"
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
                </div>
              </div>

              {error && (
                <p role="alert" className="text-sm text-red-500">
                  {error}
                </p>
              )}

              <Button type="submit" loading={create.isPending} className="self-start">
                Create structure
              </Button>
            </form>
          )}
        </Card>
      )}

      <Card>
        <h2 className="mb-3 font-medium">Fee structures</h2>
        {(structures.data ?? []).length === 0 ? (
          <EmptyState title="No fee structures yet" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-[var(--text-muted)]">
                <tr>
                  <th className="py-2">Name</th>
                  <th>Class</th>
                  <th className="text-right">Annual total</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {(structures.data ?? []).map((s) => (
                  <tr key={s.id} className="border-t border-[var(--border)]">
                    <td className="py-2 font-medium">{s.name}</td>
                    <td>{s.class_name || 'Any'}</td>
                    <td className="text-right tabular-nums">{formatMoney(s.annual_total)}</td>
                    <td>
                      {s.is_published ? (
                        <span className="text-green-600">Published</span>
                      ) : (
                        <span className="text-[var(--text-muted)]">Draft</span>
                      )}
                    </td>
                    <td className="text-right">
                      <Link href={`/fees/${s.id}`} className="text-brand-600 underline">
                        Open
                      </Link>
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

// ─── terms ───────────────────────────────────────────────────────────────────

function Terms() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const canManage = can('fee.manage');
  const [error, setError] = useState<string | null>(null);

  const terms = useQuery({ queryKey: ['fee-terms'], queryFn: () => api.fees.listTerms() });

  const create = useMutation({
    mutationFn: (form: FormData) =>
      api.fees.createTerm({
        name: String(form.get('name') ?? ''),
        sequence: Number(form.get('sequence') ?? 1),
        due_date: String(form.get('due_date') ?? ''),
        grace_until: String(form.get('grace_until') ?? '') || undefined,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['fee-terms'] });
      setError(null);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not create the term'),
  });

  return (
    <>
      {canManage && (
        <Card className="mb-4">
          <h2 className="font-medium">New term</h2>
          <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
            Terms, quarters or months — the shape is the same, only the count differs. Add as many
            as the school bills in a year.
          </p>
          <form
            className="grid gap-4 sm:grid-cols-4"
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate(new FormData(e.currentTarget));
            }}
          >
            <Field label="Name" name="name" required placeholder="Term 1" />
            <Field label="Order" name="sequence" type="number" min={1} required defaultValue={1} />
            <Field label="Due date" name="due_date" type="date" required />
            <Field label="Grace until" name="grace_until" type="date" />
            {error && (
              <p role="alert" className="text-sm text-red-500 sm:col-span-4">
                {error}
              </p>
            )}
            <Button type="submit" loading={create.isPending} className="self-end">
              Add term
            </Button>
          </form>
        </Card>
      )}

      <Card>
        <h2 className="mb-3 font-medium">Terms this session</h2>
        {(terms.data ?? []).length === 0 ? (
          <EmptyState title="No terms yet" hint="Fees are billed against terms, so start here." />
        ) : (
          <table className="w-full text-sm">
            <thead className="text-left text-[var(--text-muted)]">
              <tr>
                <th className="py-2">#</th>
                <th>Name</th>
                <th>Due</th>
                <th>Grace until</th>
              </tr>
            </thead>
            <tbody>
              {(terms.data ?? []).map((t) => (
                <tr key={t.id} className="border-t border-[var(--border)]">
                  <td className="py-2">{t.sequence}</td>
                  <td className="font-medium">{t.name}</td>
                  <td>{t.due_date}</td>
                  <td>{t.grace_until ?? '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
    </>
  );
}

// ─── heads ───────────────────────────────────────────────────────────────────

function Heads() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const canManage = can('fee.manage');
  const [error, setError] = useState<string | null>(null);

  const heads = useQuery({ queryKey: ['fee-heads'], queryFn: () => api.fees.listHeads() });

  const create = useMutation({
    mutationFn: (form: FormData) =>
      api.fees.createHead({
        code: String(form.get('code') ?? ''),
        name: String(form.get('name') ?? ''),
        is_recurring: form.get('is_recurring') === 'on',
        is_refundable: form.get('is_refundable') === 'on',
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['fee-heads'] });
      setError(null);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Could not add the fee head'),
  });

  return (
    <>
      {canManage && (
        <Card className="mb-4">
          <h2 className="font-medium">New fee head</h2>
          <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
            Anything the school charges for. Add your own — nothing here is a fixed list.
          </p>
          <form
            className="grid gap-4 sm:grid-cols-2"
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate(new FormData(e.currentTarget));
            }}
          >
            <Field label="Code" name="code" required placeholder="SMARTCLASS" />
            <Field label="Name" name="name" required placeholder="Smart Class Fee" />
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" name="is_recurring" defaultChecked />
              Charged every term
            </label>
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" name="is_refundable" />
              Refundable deposit (held, not earned)
            </label>
            {error && (
              <p role="alert" className="text-sm text-red-500 sm:col-span-2">
                {error}
              </p>
            )}
            <Button type="submit" loading={create.isPending} className="self-start">
              Add fee head
            </Button>
          </form>
        </Card>
      )}

      <Card>
        <h2 className="mb-3 font-medium">Fee heads</h2>
        <table className="w-full text-sm">
          <thead className="text-left text-[var(--text-muted)]">
            <tr>
              <th className="py-2">Code</th>
              <th>Name</th>
              <th>Charged</th>
              <th>Posts to</th>
            </tr>
          </thead>
          <tbody>
            {(heads.data ?? []).map((h) => (
              <tr key={h.id} className="border-t border-[var(--border)]">
                <td className="py-2 font-mono text-xs">{h.code}</td>
                <td className="font-medium">{h.name}</td>
                <td>{h.is_recurring ? 'Every term' : 'Once'}</td>
                <td>
                  {h.is_refundable ? (
                    <span title="A deposit is money held, not income">Deposit (liability)</span>
                  ) : (
                    'Income'
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </>
  );
}
