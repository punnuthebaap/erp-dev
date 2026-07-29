'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '@erp/api-client';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

export default function ClassesPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [showForm, setShowForm] = useState(false);
  const [sectionNames, setSectionNames] = useState('A, B');

  // A school with no active session cannot have classes at all, so this query
  // failing is an expected state with its own empty view — not an error banner.
  const session = useQuery({
    queryKey: ['session', 'active'],
    queryFn: () => api.academics.activeSession(),
    retry: false,
  });

  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
    enabled: session.isSuccess,
  });

  const createClass = useMutation({
    mutationFn: (form: FormData) =>
      api.academics.createClass({
        name: String(form.get('name') ?? ''),
        level: Number(form.get('level') ?? 0),
        sections: sectionNames
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
          .map((name) => ({
            name,
            capacity: Number(form.get('capacity')) || undefined,
          })),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['classes'] });
      setShowForm(false);
    },
  });

  const createSession = useMutation({
    mutationFn: (form: FormData) =>
      api.academics.createSession({
        name: String(form.get('name') ?? ''),
        start_date: String(form.get('start_date') ?? ''),
        end_date: String(form.get('end_date') ?? ''),
        activate: true,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['session', 'active'] });
      void queryClient.invalidateQueries({ queryKey: ['classes'] });
    },
  });

  if (session.isPending) {
    return <p className="text-sm text-[var(--text-muted)]">Loading…</p>;
  }

  // No session yet: the only useful action is to create one, so that is the
  // whole screen rather than an error next to an unusable table.
  if (session.isError) {
    return (
      <>
        <PageHeader title="Classes" />
        <Card className="max-w-lg">
          <h2 className="font-medium">Set up your academic session</h2>
          <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
            Classes, students and attendance all belong to a session. Create one to begin.
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              createSession.mutate(new FormData(e.currentTarget));
            }}
            className="grid gap-4 sm:grid-cols-3"
          >
            <Field label="Session name" name="name" required defaultValue="2026-27" />
            <Field label="Starts" name="start_date" type="date" required />
            <Field label="Ends" name="end_date" type="date" required />
            <div className="sm:col-span-3">
              <Button type="submit" loading={createSession.isPending}>
                Create and activate
              </Button>
              {createSession.error && (
                <p role="alert" className="mt-2 text-sm text-red-500">
                  {createSession.error.message}
                </p>
              )}
            </div>
          </form>
        </Card>
      </>
    );
  }

  const fieldError = (name: string) =>
    createClass.error instanceof ApiError ? createClass.error.fieldError(name) : undefined;

  return (
    <>
      <PageHeader
        title="Classes"
        action={
          <div className="flex items-center gap-3">
            <span className="text-xs text-[var(--text-muted)]">{session.data?.name}</span>
            {can('academics.manage') && !showForm && (
              <Button onClick={() => setShowForm(true)}>Add class</Button>
            )}
          </div>
        }
      />

      {showForm && (
        <Card className="mb-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              createClass.mutate(new FormData(e.currentTarget));
            }}
            className="grid gap-4 sm:grid-cols-4"
          >
            <Field label="Class name" name="name" required error={fieldError('name')} />
            <Field
              label="Level"
              name="level"
              type="number"
              required
              hint="Nursery -2, LKG -1, UKG 0, I = 1"
              error={fieldError('level')}
            />
            <div className="flex flex-col gap-1.5">
              <label htmlFor="sections" className="text-sm font-medium">
                Sections
              </label>
              <input
                id="sections"
                value={sectionNames}
                onChange={(e) => setSectionNames(e.target.value)}
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              />
              <p className="text-xs text-[var(--text-muted)]">Comma separated</p>
            </div>
            <Field label="Capacity per section" name="capacity" type="number" />

            {createClass.error && (
              <p role="alert" className="text-sm text-red-500 sm:col-span-4">
                {createClass.error.message}
              </p>
            )}
            <div className="flex gap-2 sm:col-span-4">
              <Button type="submit" loading={createClass.isPending}>
                Create
              </Button>
              <Button type="button" variant="ghost" onClick={() => setShowForm(false)}>
                Cancel
              </Button>
            </div>
          </form>
        </Card>
      )}

      {classes.isPending && <p className="text-sm text-[var(--text-muted)]">Loading classes…</p>}
      {classes.data?.length === 0 && (
        <EmptyState
          title="No classes yet"
          hint="Add them here, or bulk import from a spreadsheet."
        />
      )}

      <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {classes.data?.map((c) => (
          <Card key={c.id}>
            <div className="flex items-baseline justify-between">
              <h3 className="font-medium">{c.name}</h3>
              <span className="text-xs text-[var(--text-muted)]">{c.student_count} students</span>
            </div>
            <ul className="mt-3 flex flex-col gap-1.5">
              {c.sections.map((s) => (
                <li key={s.id} className="flex items-center justify-between text-sm">
                  <span>
                    Section {s.name}
                    {s.class_teacher && (
                      <span className="text-[var(--text-muted)]"> · {s.class_teacher}</span>
                    )}
                  </span>
                  <span className="text-xs text-[var(--text-muted)]">
                    {s.student_count}
                    {s.capacity ? ` / ${s.capacity}` : ''}
                  </span>
                </li>
              ))}
              {c.sections.length === 0 && (
                <li className="text-sm text-[var(--text-muted)]">No sections</li>
              )}
            </ul>
          </Card>
        ))}
      </div>
    </>
  );
}
