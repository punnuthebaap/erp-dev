'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '@erp/api-client';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

export default function StaffPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(1);
  const [showForm, setShowForm] = useState(false);

  const staff = useQuery({
    queryKey: ['staff', { search, page }],
    queryFn: () => api.staff.list({ search: search || undefined, page, per_page: 25 }),
    retry: false,
  });

  const create = useMutation({
    mutationFn: (form: FormData) =>
      api.staff.create({
        employee_code: String(form.get('employee_code') ?? ''),
        first_name: String(form.get('first_name') ?? ''),
        last_name: String(form.get('last_name') ?? '') || undefined,
        phone: String(form.get('phone') ?? '') || undefined,
        email: String(form.get('email') ?? '') || undefined,
        date_of_joining: String(form.get('date_of_joining') ?? '') || undefined,
        gender: (String(form.get('gender') ?? '') || undefined) as 'male' | 'female' | undefined,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['staff'] });
      setShowForm(false);
    },
  });

  const fieldError = (n: string) =>
    create.error instanceof ApiError ? create.error.fieldError(n) : undefined;

  return (
    <>
      <PageHeader
        title="Staff"
        action={
          can('staff.manage') && !showForm ? (
            <Button onClick={() => setShowForm(true)}>Add staff</Button>
          ) : null
        }
      />

      {showForm && (
        <Card className="mb-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate(new FormData(e.currentTarget));
            }}
            className="grid gap-4 sm:grid-cols-3"
          >
            <Field
              label="Employee code"
              name="employee_code"
              required
              error={fieldError('employee_code')}
            />
            <Field label="First name" name="first_name" required />
            <Field label="Last name" name="last_name" />
            <Field label="Phone" name="phone" inputMode="tel" />
            <Field label="Email" name="email" type="email" />
            <Field label="Date of joining" name="date_of_joining" type="date" />

            {create.error && (
              <p role="alert" className="text-sm text-red-500 sm:col-span-3">
                {create.error.message}
              </p>
            )}
            <div className="flex gap-2 sm:col-span-3">
              <Button type="submit" loading={create.isPending}>
                Add
              </Button>
              <Button type="button" variant="ghost" onClick={() => setShowForm(false)}>
                Cancel
              </Button>
            </div>
          </form>
        </Card>
      )}

      <input
        value={search}
        onChange={(e) => {
          setSearch(e.target.value);
          setPage(1);
        }}
        placeholder="Search name, code or phone"
        className="mb-4 w-full max-w-md rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
      />

      {staff.isPending && <p className="text-sm text-[var(--text-muted)]">Loading…</p>}
      {staff.isError && (
        <p role="alert" className="text-sm text-red-500">
          {staff.error.message}
        </p>
      )}
      {staff.data?.data.length === 0 && <EmptyState title="No staff found" />}

      {!!staff.data?.data.length && (
        <Card className="overflow-x-auto p-0">
          <table className="w-full text-sm">
            <thead className="border-b border-[var(--border)] text-left text-xs text-[var(--text-muted)]">
              <tr>
                <th className="px-4 py-3 font-medium">Code</th>
                <th className="px-4 py-3 font-medium">Name</th>
                <th className="px-4 py-3 font-medium">Designation</th>
                <th className="px-4 py-3 font-medium">Phone</th>
                <th className="px-4 py-3 font-medium">Status</th>
              </tr>
            </thead>
            <tbody>
              {staff.data.data.map((s) => (
                <tr key={s.id} className="border-b border-[var(--border)] last:border-0">
                  <td className="px-4 py-3 font-mono text-xs">{s.employee_code}</td>
                  <td className="px-4 py-3">
                    {s.first_name} {s.last_name ?? ''}
                  </td>
                  <td className="px-4 py-3">{s.designation ?? '—'}</td>
                  <td className="px-4 py-3">{s.phone ?? '—'}</td>
                  <td className="px-4 py-3 capitalize">{s.status.replace('_', ' ')}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}

      {!!staff.data && staff.data.meta.total_pages > 1 && (
        <div className="mt-4 flex items-center gap-3 text-sm">
          <Button variant="ghost" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
            Previous
          </Button>
          <span className="text-[var(--text-muted)]">
            Page {staff.data.meta.page} of {staff.data.meta.total_pages} · {staff.data.meta.total}{' '}
            staff
          </span>
          <Button
            variant="ghost"
            disabled={page >= staff.data.meta.total_pages}
            onClick={() => setPage((p) => p + 1)}
          >
            Next
          </Button>
        </div>
      )}
    </>
  );
}
