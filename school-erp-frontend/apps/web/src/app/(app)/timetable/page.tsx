'use client';

import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import type { TimetableGrid, TimetableGridRow, UUID } from '@erp/types';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * The timetable, read as a wall chart.
 *
 * The grid is pivoted server-side, so this screen places cells rather than
 * working out what belongs where. That matters because a free period and a break
 * are indistinguishable in a list of slots and completely different here: a
 * break is a row with no cells at all, a free period is an empty cell in a
 * teaching row.
 *
 * Every dropdown is fetched. The bell schedule, the working week, the subjects
 * and the teachers are all a school's own data.
 */
export default function TimetablePage() {
  const { can } = useSession();
  const [classId, setClassId] = useState<UUID | ''>('');
  const [sectionId, setSectionId] = useState<UUID | ''>('');
  const [mine, setMine] = useState(false);

  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
  });
  // Sections belong to a class, so the pick cascades. Not a nicety: two sections
  // named "A" in different classes are indistinguishable in a flat list.
  const sections = useQuery({
    queryKey: ['sections', classId],
    queryFn: () => api.academics.listSections(classId as UUID),
    enabled: !!classId,
  });

  const grid = useQuery({
    queryKey: ['timetable', mine ? 'me' : sectionId],
    queryFn: () => (mine ? api.timetable.mine() : api.timetable.section(sectionId as UUID)),
    enabled: mine || !!sectionId,
  });

  if (!can('timetable.read')) return <EmptyState title="You do not have access to the timetable" />;

  return (
    <>
      {/*
        No "edit the bell schedule" link yet — that screen is the next stage, and
        a link to a page that does not exist is the mistake lib/nav.ts warns
        about. The API is there (`PUT /timetable/schedules/:id/periods`); the UI
        for it lands with the slot editor it belongs beside.
      */}
      <PageHeader title="Timetable" />

      <Card className="mb-4">
        <div className="flex flex-wrap items-end gap-4">
          <div className="flex flex-col gap-1.5">
            <label htmlFor="class" className="text-sm font-medium">
              Class
            </label>
            <select
              id="class"
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              value={classId}
              onChange={(e) => {
                setClassId(e.target.value as UUID);
                setSectionId('');
              }}
            >
              <option value="">Choose…</option>
              {(classes.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </div>

          <div className="flex flex-col gap-1.5">
            <label htmlFor="section" className="text-sm font-medium">
              Section
            </label>
            <select
              id="section"
              disabled={!classId}
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm disabled:opacity-50"
              value={sectionId}
              onChange={(e) => {
                setSectionId(e.target.value as UUID);
                setMine(false);
              }}
            >
              <option value="">Choose…</option>
              {(sections.data ?? []).map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </div>
          <Button
            type="button"
            variant={mine ? undefined : 'ghost'}
            onClick={() => {
              setMine(true);
              setSectionId('');
            }}
          >
            My timetable
          </Button>
        </div>
      </Card>

      {grid.isLoading && <EmptyState title="Loading…" />}
      {grid.data && <Chart grid={grid.data} />}
      {!grid.isLoading && !grid.data && (
        <EmptyState title="Pick a section" hint="Or open your own timetable if you teach." />
      )}
    </>
  );
}

function Chart({ grid }: { grid: TimetableGrid }) {
  if (grid.days.length === 0) {
    return (
      <EmptyState
        title="No working days set up yet"
        hint="Set the bell schedule and the working week before building a timetable."
      />
    );
  }

  return (
    <Card>
      <h2 className="mb-3 font-medium">{grid.title}</h2>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[48rem] border-collapse text-sm">
          <thead>
            <tr className="text-left text-[var(--text-muted)]">
              <th className="w-40 py-2 pr-2">Period</th>
              {grid.days.map((d) => (
                <th key={d.day_of_week} className="px-2 py-2">
                  {d.day_name.slice(0, 3)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {grid.rows.map((row) => (
              <Row key={row.period.id} row={row} />
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function Row({ row }: { row: TimetableGridRow }) {
  const teaching = row.period.kind === 'teaching';

  // A break spans the whole week as one band. Rendering empty cells for lunch
  // would read as five free periods, which is the opposite of what it means.
  if (!teaching) {
    return (
      <tr className="border-t border-[var(--border)]">
        <td className="py-2 pr-2">
          <span className="font-medium">{row.period.name}</span>
          <span className="block text-xs text-[var(--text-muted)]">
            {row.period.starts_at}–{row.period.ends_at}
          </span>
        </td>
        <td
          colSpan={row.cells.length}
          className="bg-[var(--surface-raised)] px-2 py-2 text-center text-xs text-[var(--text-muted)]"
        >
          {row.period.name}
        </td>
      </tr>
    );
  }

  return (
    <tr className="border-t border-[var(--border)] align-top">
      <td className="py-2 pr-2">
        <span className="font-medium">{row.period.name}</span>
        <span className="block text-xs text-[var(--text-muted)]">
          {row.period.starts_at}–{row.period.ends_at}
        </span>
      </td>
      {row.cells.map((cell, i) => (
        <td key={i} className="px-2 py-2">
          {cell ? (
            <>
              <span className="font-medium">{cell.subject_code || cell.subject_name}</span>
              {cell.teacher_name && (
                <span className="block text-xs text-[var(--text-muted)]">{cell.teacher_name}</span>
              )}
              {cell.room && (
                <span className="block text-xs text-[var(--text-muted)]">{cell.room}</span>
              )}
            </>
          ) : (
            <span className="text-[var(--text-muted)]">—</span>
          )}
        </td>
      ))}
    </tr>
  );
}
