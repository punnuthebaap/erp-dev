'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '@erp/api-client';
import type { GuardianRequest } from '@erp/types';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

export default function StudentsPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();

  const [search, setSearch] = useState('');
  const [sectionId, setSectionId] = useState('');
  const [page, setPage] = useState(1);
  const [showForm, setShowForm] = useState(false);

  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
    retry: false,
  });

  const students = useQuery({
    queryKey: ['students', { search, sectionId, page }],
    queryFn: () =>
      api.students.list({
        search: search || undefined,
        section_id: sectionId || undefined,
        page,
        per_page: 25,
      }),
    retry: false,
  });

  const admit = useMutation({
    mutationFn: (form: FormData) => {
      const guardians: GuardianRequest[] = [];
      const father = String(form.get('father_name') ?? '').trim();
      const mother = String(form.get('mother_name') ?? '').trim();
      if (father) {
        guardians.push({
          relation: 'father',
          name: father,
          phone: String(form.get('father_phone') ?? '') || undefined,
          is_primary: true,
        });
      }
      if (mother) {
        guardians.push({
          relation: 'mother',
          name: mother,
          phone: String(form.get('mother_phone') ?? '') || undefined,
          is_primary: !father,
        });
      }

      return api.students.admit({
        first_name: String(form.get('first_name') ?? ''),
        last_name: String(form.get('last_name') ?? '') || undefined,
        // Left blank, the server generates the next number for the branch.
        admission_no: String(form.get('admission_no') ?? '') || undefined,
        gender: (String(form.get('gender') ?? '') || undefined) as 'male' | 'female' | undefined,
        date_of_birth: String(form.get('date_of_birth') ?? '') || undefined,
        section_id: String(form.get('section_id') ?? ''),
        // The section determines the class; sending both keeps the API honest.
        class_id:
          classes.data?.find((c) => c.sections.some((s) => s.id === form.get('section_id')))?.id ??
          '',
        roll_no: String(form.get('roll_no') ?? '') || undefined,
        guardians,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['students'] });
      void queryClient.invalidateQueries({ queryKey: ['classes'] });
      setShowForm(false);
    },
  });

  const sections = (classes.data ?? []).flatMap((c) =>
    c.sections.map((s) => ({ id: s.id, label: `${c.name} — ${s.name}` })),
  );
  const fieldError = (n: string) =>
    admit.error instanceof ApiError ? admit.error.fieldError(n) : undefined;

  return (
    <>
      <PageHeader
        title="Students"
        action={
          can('student.manage') && !showForm && sections.length > 0 ? (
            <Button onClick={() => setShowForm(true)}>Admit student</Button>
          ) : null
        }
      />

      {sections.length === 0 && !classes.isPending && (
        <EmptyState
          title="Create classes first"
          hint="A student is admitted into a section, so classes and sections have to exist before anyone can be admitted."
        />
      )}

      {showForm && (
        <Card className="mb-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              admit.mutate(new FormData(e.currentTarget));
            }}
            className="grid gap-4 sm:grid-cols-3"
          >
            <Field label="First name" name="first_name" required error={fieldError('first_name')} />
            <Field label="Last name" name="last_name" />
            <Field
              label="Admission no."
              name="admission_no"
              hint="Leave blank to generate"
              error={fieldError('admission_no')}
            />

            <div className="flex flex-col gap-1.5">
              <label htmlFor="section_id" className="text-sm font-medium">
                Class &amp; section
              </label>
              <select
                id="section_id"
                name="section_id"
                required
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              >
                {sections.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.label}
                  </option>
                ))}
              </select>
            </div>
            <Field label="Roll no." name="roll_no" error={fieldError('roll_no')} />
            <div className="flex flex-col gap-1.5">
              <label htmlFor="gender" className="text-sm font-medium">
                Gender
              </label>
              <select
                id="gender"
                name="gender"
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              >
                <option value="">—</option>
                <option value="male">Male</option>
                <option value="female">Female</option>
                <option value="other">Other</option>
              </select>
            </div>

            <Field label="Date of birth" name="date_of_birth" type="date" />
            <Field label="Father's name" name="father_name" />
            <Field label="Father's phone" name="father_phone" inputMode="tel" />
            <Field label="Mother's name" name="mother_name" />
            <Field label="Mother's phone" name="mother_phone" inputMode="tel" />

            {admit.error && (
              <p role="alert" className="text-sm text-red-500 sm:col-span-3">
                {admit.error.message}
              </p>
            )}
            <div className="flex gap-2 sm:col-span-3">
              <Button type="submit" loading={admit.isPending}>
                Admit
              </Button>
              <Button type="button" variant="ghost" onClick={() => setShowForm(false)}>
                Cancel
              </Button>
            </div>
          </form>
        </Card>
      )}

      <div className="mb-4 flex flex-wrap gap-3">
        <input
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(1);
          }}
          placeholder="Search name, admission no. or phone"
          className="min-w-64 flex-1 rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
        />
        <select
          value={sectionId}
          onChange={(e) => {
            setSectionId(e.target.value);
            setPage(1);
          }}
          className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
        >
          <option value="">All sections</option>
          {sections.map((s) => (
            <option key={s.id} value={s.id}>
              {s.label}
            </option>
          ))}
        </select>
      </div>

      {students.isPending && <p className="text-sm text-[var(--text-muted)]">Loading…</p>}
      {students.isError && (
        <p role="alert" className="text-sm text-red-500">
          {students.error.message}
        </p>
      )}
      {students.data?.data.length === 0 && <EmptyState title="No students match" />}

      {!!students.data?.data.length && (
        <Card className="overflow-x-auto p-0">
          <table className="w-full text-sm">
            <thead className="border-b border-[var(--border)] text-left text-xs text-[var(--text-muted)]">
              <tr>
                <th className="px-4 py-3 font-medium">Adm. no.</th>
                <th className="px-4 py-3 font-medium">Name</th>
                <th className="px-4 py-3 font-medium">Class</th>
                <th className="px-4 py-3 font-medium">Roll</th>
                <th className="px-4 py-3 font-medium">Status</th>
              </tr>
            </thead>
            <tbody>
              {students.data.data.map((s) => (
                <tr key={s.id} className="border-b border-[var(--border)] last:border-0">
                  <td className="px-4 py-3 font-mono text-xs">{s.admission_no}</td>
                  <td className="px-4 py-3">
                    {s.first_name} {s.last_name ?? ''}
                  </td>
                  <td className="px-4 py-3">
                    {s.class ? `${s.class} — ${s.section}` : '—'}
                  </td>
                  <td className="px-4 py-3">{s.roll_no ?? '—'}</td>
                  <td className="px-4 py-3 capitalize">{s.status}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}

      {!!students.data && students.data.meta.total_pages > 1 && (
        <div className="mt-4 flex items-center gap-3 text-sm">
          <Button variant="ghost" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
            Previous
          </Button>
          <span className="text-[var(--text-muted)]">
            Page {students.data.meta.page} of {students.data.meta.total_pages} ·{' '}
            {students.data.meta.total} students
          </span>
          <Button
            variant="ghost"
            disabled={page >= students.data.meta.total_pages}
            onClick={() => setPage((p) => p + 1)}
          >
            Next
          </Button>
        </div>
      )}
    </>
  );
}
