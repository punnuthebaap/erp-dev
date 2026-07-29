'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useMemo, useState } from 'react';
import type { AttendanceStatus, RosterEntry } from '@erp/types';
import { ATTENDANCE_STATUSES } from '@erp/types';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

const today = () => new Date().toISOString().slice(0, 10);

/**
 * The register. This is the screen a teacher opens every morning, on a phone, in
 * a corridor, so it is optimised for one thing: forty taps in under a minute.
 *
 * Marks are held locally until Save. Saving per tap would be a nicer demo and a
 * worse product — a teacher who taps the wrong row would have already written it,
 * and a flaky staffroom connection would leave half a register committed.
 */
export default function AttendancePage() {
  const { can } = useSession();
  const queryClient = useQueryClient();

  const [date, setDate] = useState(today);
  const [sectionId, setSectionId] = useState('');
  const [period, setPeriod] = useState(0);
  const [draft, setDraft] = useState<Record<string, AttendanceStatus>>({});
  const [saved, setSaved] = useState<string | null>(null);

  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
  });

  // Flattened so the picker is one <select> rather than two dependent ones. A
  // teacher knows which section they are about to teach; making them pick a
  // class first is a step for the software's benefit, not theirs.
  const sections = useMemo(
    () =>
      (classes.data ?? []).flatMap((c) =>
        (c.sections ?? []).map((s) => ({
          id: s.id,
          label: `${c.name}-${s.name}`,
        })),
      ),
    [classes.data],
  );

  useEffect(() => {
    if (!sectionId && sections[0]) setSectionId(sections[0].id);
  }, [sections, sectionId]);

  const roster = useQuery({
    queryKey: ['roster', sectionId, date, period],
    queryFn: () => api.attendance.roster(sectionId, date, period),
    enabled: !!sectionId,
  });

  // Server marks are the baseline; the draft only holds what this session changed.
  useEffect(() => {
    setDraft({});
    setSaved(null);
  }, [sectionId, date, period]);

  const statusOf = (s: RosterEntry): AttendanceStatus | null => draft[s.enrollment_id] ?? s.status;

  const save = useMutation({
    mutationFn: () => {
      const entries = (roster.data?.students ?? [])
        .map((s) => ({ enrollment_id: s.enrollment_id, status: statusOf(s) }))
        .filter((e): e is { enrollment_id: string; status: AttendanceStatus } => e.status !== null);
      return api.attendance.mark({
        section_id: sectionId,
        date,
        period,
        entries,
      });
    },
    onSuccess: (res) => {
      setDraft({});
      setSaved(`Saved ${res.marked} students · ${res.absent} absent`);
      void queryClient.invalidateQueries({ queryKey: ['roster'] });
    },
  });

  if (!can('attendance.read')) {
    return <EmptyState title="You do not have access to attendance" />;
  }

  const students = roster.data?.students ?? [];
  const unmarked = students.filter((s) => statusOf(s) === null).length;
  const canMark = can('attendance.mark');
  const dirty = Object.keys(draft).length > 0;

  const markAll = (status: AttendanceStatus) =>
    setDraft(Object.fromEntries(students.map((s) => [s.enrollment_id, status])));

  return (
    <>
      <PageHeader title="Attendance" />

      <Card className="mb-4">
        <div className="flex flex-wrap items-end gap-4">
          <label className="flex flex-col gap-1.5 text-sm">
            <span className="font-medium">Section</span>
            <select
              value={sectionId}
              onChange={(e) => setSectionId(e.target.value)}
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
            >
              {sections.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.label}
                </option>
              ))}
            </select>
          </label>

          <label className="flex flex-col gap-1.5 text-sm">
            <span className="font-medium">Date</span>
            <input
              type="date"
              value={date}
              max={today()}
              onChange={(e) => setDate(e.target.value)}
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
            />
          </label>

          {roster.data?.mode === 'period' && (
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="font-medium">Period</span>
              <select
                value={period}
                onChange={(e) => setPeriod(Number(e.target.value))}
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              >
                {Array.from({ length: 8 }, (_, i) => i + 1).map((p) => (
                  <option key={p} value={p}>
                    Period {p}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>

        {roster.data?.is_closed && (
          <p className="mt-4 rounded-lg bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-400">
            The school is closed on this date ({roster.data.closed_for}). You can still mark a
            makeup class, but it will count towards attendance.
          </p>
        )}
      </Card>

      {roster.isPending && !!sectionId && (
        <p className="text-sm text-[var(--text-muted)]">Loading the register…</p>
      )}
      {roster.isError && (
        <p role="alert" className="text-sm text-red-500">
          {roster.error.message}
        </p>
      )}
      {sections.length === 0 && !classes.isPending && (
        <EmptyState
          title="No sections yet"
          hint="Set up classes and sections before taking attendance."
        />
      )}

      {students.length > 0 && (
        <>
          {canMark && (
            <div className="mb-3 flex flex-wrap items-center gap-2">
              <span className="text-sm text-[var(--text-muted)]">Mark everyone:</span>
              <Button variant="ghost" onClick={() => markAll('present')}>
                All present
              </Button>
              <Button variant="ghost" onClick={() => setDraft({})}>
                Reset
              </Button>
              <span className="ml-auto text-sm text-[var(--text-muted)]">
                {students.length - unmarked} of {students.length} marked
              </span>
            </div>
          )}

          <Card className="p-0">
            <ul>
              {students.map((s) => {
                const status = statusOf(s);
                return (
                  <li
                    key={s.enrollment_id}
                    className="flex flex-wrap items-center gap-3 border-b border-[var(--border)] px-4 py-3 last:border-0"
                  >
                    <span className="w-8 font-mono text-xs text-[var(--text-muted)]">
                      {s.roll_no ?? '—'}
                    </span>
                    <span className="min-w-40 flex-1 text-sm">{s.name}</span>

                    {canMark ? (
                      <div className="flex flex-wrap gap-1">
                        {ATTENDANCE_STATUSES.map((opt) => (
                          <button
                            key={opt.value}
                            type="button"
                            aria-pressed={status === opt.value}
                            title={opt.label}
                            onClick={() =>
                              setDraft((d) => ({
                                ...d,
                                [s.enrollment_id]: opt.value,
                              }))
                            }
                            className={statusButtonClass(opt.value, status === opt.value)}
                          >
                            {opt.short}
                          </button>
                        ))}
                      </div>
                    ) : (
                      <span className="text-sm capitalize">
                        {status?.replace('_', ' ') ?? 'Not marked'}
                      </span>
                    )}
                  </li>
                );
              })}
            </ul>
          </Card>

          {canMark && (
            <div className="mt-4 flex flex-wrap items-center gap-3">
              <Button
                loading={save.isPending}
                disabled={!dirty && unmarked === students.length}
                onClick={() => save.mutate()}
              >
                Save register
              </Button>
              {unmarked > 0 && (
                <span className="text-sm text-[var(--text-muted)]">
                  {unmarked} student{unmarked === 1 ? '' : 's'} still unmarked — they will be left
                  as they are, not marked absent.
                </span>
              )}
              {saved && <span className="text-sm text-emerald-600">{saved}</span>}
              {save.error && (
                <span role="alert" className="text-sm text-red-500">
                  {save.error.message}
                </span>
              )}
            </div>
          )}
        </>
      )}
    </>
  );
}

function statusButtonClass(value: AttendanceStatus, active: boolean) {
  const tone =
    value === 'present'
      ? 'bg-emerald-600 text-white'
      : value === 'absent'
        ? 'bg-red-600 text-white'
        : 'bg-amber-500 text-white';
  return [
    'size-9 rounded-lg border text-xs font-semibold transition-colors',
    active
      ? tone + ' border-transparent'
      : 'border-[var(--border)] hover:bg-[var(--surface-raised)]',
  ].join(' ');
}
