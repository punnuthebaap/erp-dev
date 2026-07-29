'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '@erp/api-client';
import type { CreateBranchRequest } from '@erp/types';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * Representative tenant-scoped screen: read gated on tenant.read, write gated on
 * tenant.manage, both enforced again server-side. The UI gate is convenience;
 * the API gate is the security boundary.
 */
export default function BranchesPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [showForm, setShowForm] = useState(false);

  const branches = useQuery({
    queryKey: ['branches'],
    queryFn: () => api.tenant.listBranches(),
  });

  const createBranch = useMutation({
    mutationFn: (body: CreateBranchRequest) => api.tenant.createBranch(body),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['branches'] });
      setShowForm(false);
    },
  });

  const error = createBranch.error;
  const fieldError = (name: string) =>
    error instanceof ApiError ? error.fieldError(name) : undefined;

  function onSubmit(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    createBranch.mutate({
      name: String(form.get('name') ?? ''),
      code: String(form.get('code') ?? '').toUpperCase(),
      city: String(form.get('city') ?? ''),
      phone: String(form.get('phone') ?? ''),
    });
  }

  return (
    <>
      <PageHeader
        title="Branches"
        action={
          can('tenant.manage') && !showForm ? (
            <Button onClick={() => setShowForm(true)}>Add branch</Button>
          ) : null
        }
      />

      {showForm && (
        <Card className="mb-4">
          <form onSubmit={onSubmit} className="grid gap-4 sm:grid-cols-2">
            <Field
              label="Branch name"
              name="name"
              required
              minLength={2}
              error={fieldError('name')}
            />
            <Field
              label="Code"
              name="code"
              required
              minLength={2}
              maxLength={20}
              hint="Short unique code, e.g. MAIN or JR-WING"
              error={fieldError('code')}
            />
            <Field label="City" name="city" />
            <Field label="Phone" name="phone" inputMode="tel" />

            {error && !(error instanceof ApiError && error.isValidation) && (
              <p role="alert" className="text-sm text-red-500 sm:col-span-2">
                {error instanceof Error ? error.message : 'Could not create branch'}
              </p>
            )}

            <div className="flex gap-2 sm:col-span-2">
              <Button type="submit" loading={createBranch.isPending}>
                Create
              </Button>
              <Button type="button" variant="ghost" onClick={() => setShowForm(false)}>
                Cancel
              </Button>
            </div>
          </form>
        </Card>
      )}

      {branches.isPending && <p className="text-sm text-[var(--text-muted)]">Loading branches…</p>}

      {branches.isError && (
        <p role="alert" className="text-sm text-red-500">
          {branches.error instanceof Error ? branches.error.message : 'Failed to load branches'}
        </p>
      )}

      {branches.data?.length === 0 && (
        <EmptyState title="No branches yet" hint="Every school starts with one primary branch." />
      )}

      {!!branches.data?.length && (
        <Card className="overflow-x-auto p-0">
          <table className="w-full text-sm">
            <thead className="border-b border-[var(--border)] text-left text-xs text-[var(--text-muted)]">
              <tr>
                <th className="px-4 py-3 font-medium">Name</th>
                <th className="px-4 py-3 font-medium">Code</th>
                <th className="px-4 py-3 font-medium">City</th>
                <th className="px-4 py-3 font-medium">Status</th>
              </tr>
            </thead>
            <tbody>
              {branches.data.map((b) => (
                <tr key={b.id} className="border-b border-[var(--border)] last:border-0">
                  <td className="px-4 py-3">
                    {b.name}
                    {b.is_primary && (
                      <span className="ml-2 rounded bg-brand-100 px-1.5 py-0.5 text-[0.65rem] font-medium text-brand-700">
                        PRIMARY
                      </span>
                    )}
                  </td>
                  <td className="px-4 py-3 font-mono text-xs">{b.code}</td>
                  <td className="px-4 py-3">{b.city ?? '—'}</td>
                  <td className="px-4 py-3">{b.is_active ? 'Active' : 'Inactive'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}
    </>
  );
}
