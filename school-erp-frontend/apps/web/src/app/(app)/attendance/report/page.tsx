'use client';

import { useQuery } from '@tanstack/react-query';
import { useEffect, useMemo, useState } from 'react';
import { Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

const monthStart = () => {
  const d = new Date();
  return new Date(d.getFullYear(), d.getMonth(), 1).toISOString().slice(0, 10);
};
const today = () => new Date().toISOString().slice(0, 10);

/**
 * The section report: the numbers a class teacher reads out at a PTM.
 *
 * `working_days` comes from the server's calendar, not from counting rows. A
 * percentage over marked days would quietly exclude every day nobody took the
 * register, which flatters the school and misleads the parent.
 */
export default function AttendanceReportPage() {
  const { can } = useSession();
  const [sectionId, setSectionId] = useState('');
  const [from, setFrom] = useState(monthStart);
  const [to, setTo] = useState(today);

  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
  });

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

  const report = useQuery({
    queryKey: ['attendance-summary', sectionId, from, to],
    queryFn: () => api.attendance.summary(sectionId, from, to),
    enabled: !!sectionId,
  });

  if (!can('attendance.read') && !can('attendance.report')) {
    return <EmptyState title="You do not have access to attendance reports" />;
  }

  const rows = report.data?.students ?? [];
  const atRisk = rows.filter((r) => r.working_days > 0 && r.percentage < 75).length;

  return (
    <>
      <PageHeader title="Attendance report" />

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
            <span className="font-medium">From</span>
            <input
              type="date"
              value={from}
              onChange={(e) => setFrom(e.target.value)}
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
            />
          </label>
          <label className="flex flex-col gap-1.5 text-sm">
            <span className="font-medium">To</span>
            <input
              type="date"
              value={to}
              max={today()}
              onChange={(e) => setTo(e.target.value)}
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
            />
          </label>
        </div>
      </Card>

      {report.isError && (
        <p role="alert" className="text-sm text-red-500">
          {report.error.message}
        </p>
      )}

      {report.data && (
        <>
          <div className="mb-4 flex flex-wrap gap-6 text-sm">
            <Stat label="Working days" value={report.data.working_days} />
            <Stat label="Students" value={rows.length} />
            <Stat label="Below 75%" value={atRisk} tone={atRisk > 0 ? 'bad' : undefined} />
          </div>

          {rows.length === 0 ? (
            <EmptyState title="No students enrolled in this section" />
          ) : (
            <Card className="overflow-x-auto p-0">
              <table className="w-full text-sm">
                <thead className="border-b border-[var(--border)] text-left text-xs text-[var(--text-muted)]">
                  <tr>
                    <th className="px-4 py-3 font-medium">Roll</th>
                    <th className="px-4 py-3 font-medium">Name</th>
                    <th className="px-4 py-3 font-medium">Present</th>
                    <th className="px-4 py-3 font-medium">Absent</th>
                    <th className="px-4 py-3 font-medium">Late</th>
                    <th className="px-4 py-3 font-medium">Leave</th>
                    <th className="px-4 py-3 font-medium">%</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => (
                    <tr
                      key={r.student_id}
                      className="border-b border-[var(--border)] last:border-0"
                    >
                      <td className="px-4 py-3 font-mono text-xs">{r.roll_no ?? '—'}</td>
                      <td className="px-4 py-3">{r.name}</td>
                      <td className="px-4 py-3">{r.present}</td>
                      <td className="px-4 py-3">{r.absent}</td>
                      <td className="px-4 py-3">{r.late}</td>
                      <td className="px-4 py-3">{r.leave}</td>
                      <td
                        className={`px-4 py-3 font-medium ${
                          r.percentage < 75 ? 'text-red-500' : 'text-emerald-600'
                        }`}
                      >
                        {r.percentage}%
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </Card>
          )}
        </>
      )}
    </>
  );
}

function Stat({ label, value, tone }: { label: string; value: number; tone?: 'bad' }) {
  return (
    <div>
      <p className="text-xs text-[var(--text-muted)]">{label}</p>
      <p className={`text-xl font-semibold ${tone === 'bad' ? 'text-red-500' : ''}`}>{value}</p>
    </div>
  );
}
