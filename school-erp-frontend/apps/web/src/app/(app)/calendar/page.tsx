'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { HolidayType } from '@erp/types';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

/**
 * The working calendar. It looks like a settings page and behaves like one, but
 * it is the denominator of every attendance percentage the product shows a
 * parent — a missing holiday here turns into a child marked absent on Diwali.
 */
export default function CalendarPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const canManage = can('calendar.manage');

  const settings = useQuery({
    queryKey: ['calendar-settings'],
    queryFn: () => api.calendar.settings(),
  });
  const holidays = useQuery({
    queryKey: ['holidays'],
    queryFn: () => api.calendar.listHolidays(),
  });

  const create = useMutation({
    mutationFn: (form: FormData) =>
      api.calendar.createHoliday({
        date: String(form.get('date') ?? ''),
        name: String(form.get('name') ?? ''),
        type: String(form.get('type') ?? 'holiday') as HolidayType,
        is_working: form.get('is_working') === 'on',
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['holidays'] });
      // Percentages move when the calendar does.
      void queryClient.invalidateQueries({ queryKey: ['attendance-summary'] });
      void queryClient.invalidateQueries({ queryKey: ['roster'] });
    },
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.calendar.deleteHoliday(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['holidays'] });
      void queryClient.invalidateQueries({ queryKey: ['attendance-summary'] });
    },
  });

  if (!can('calendar.read')) return <EmptyState title="You do not have access to the calendar" />;

  return (
    <>
      <PageHeader title="School calendar" />

      <Card className="mb-4">
        <h2 className="font-medium">Working week</h2>
        <p className="mt-1 text-sm text-[var(--text-muted)]">
          {settings.data
            ? settings.data.weekly_offs.length === 0
              ? 'Every day is a working day.'
              : `Closed on ${settings.data.weekly_offs.map((d) => DAYS[d]).join(', ')}.`
            : 'Loading…'}
        </p>
        {settings.data && (
          <p className="mt-2 text-sm text-[var(--text-muted)]">
            Attendance is taken{' '}
            {settings.data.mode === 'daily'
              ? 'once a day'
              : `per period (${settings.data.periods_per_day} a day)`}
            . Absence alerts are{' '}
            {settings.data.notify_absent
              ? `sent to guardians after ${settings.data.notify_after.slice(0, 5)}`
              : 'switched off'}
            .
          </p>
        )}
      </Card>

      {canManage && (
        <Card className="mb-4">
          <h2 className="mb-3 font-medium">Declare a holiday</h2>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate(new FormData(e.currentTarget));
              e.currentTarget.reset();
            }}
            className="flex flex-wrap items-end gap-4"
          >
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="font-medium">Date</span>
              <input
                type="date"
                name="date"
                required
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              />
            </label>
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="font-medium">Name</span>
              <input
                name="name"
                required
                placeholder="Independence Day"
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              />
            </label>
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="font-medium">Type</span>
              <select
                name="type"
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              >
                <option value="holiday">Holiday</option>
                <option value="vacation">Vacation</option>
                <option value="exam">Exam</option>
                <option value="event">Event</option>
              </select>
            </label>
            <label className="flex items-center gap-2 pb-2.5 text-sm">
              <input type="checkbox" name="is_working" />
              Still a working day
            </label>
            <Button type="submit" loading={create.isPending}>
              Add
            </Button>
          </form>
          {create.error && (
            <p role="alert" className="mt-2 text-sm text-red-500">
              {create.error.message}
            </p>
          )}
        </Card>
      )}

      {holidays.data?.length === 0 && (
        <EmptyState
          title="No holidays declared"
          hint="Until one is added, every weekday counts towards attendance."
        />
      )}

      {!!holidays.data?.length && (
        <Card className="overflow-x-auto p-0">
          <table className="w-full text-sm">
            <thead className="border-b border-[var(--border)] text-left text-xs text-[var(--text-muted)]">
              <tr>
                <th className="px-4 py-3 font-medium">Date</th>
                <th className="px-4 py-3 font-medium">Name</th>
                <th className="px-4 py-3 font-medium">Type</th>
                <th className="px-4 py-3 font-medium">Counts as</th>
                {canManage && <th className="px-4 py-3" />}
              </tr>
            </thead>
            <tbody>
              {holidays.data.map((h) => (
                <tr key={h.id} className="border-b border-[var(--border)] last:border-0">
                  <td className="px-4 py-3 font-mono text-xs">{h.date}</td>
                  <td className="px-4 py-3">{h.name}</td>
                  <td className="px-4 py-3 capitalize">{h.type}</td>
                  <td className="px-4 py-3 text-[var(--text-muted)]">
                    {h.is_working ? 'Working day' : 'Closed'}
                  </td>
                  {canManage && (
                    <td className="px-4 py-3 text-right">
                      <button
                        type="button"
                        onClick={() => remove.mutate(h.id)}
                        className="text-sm text-red-500 hover:underline"
                      >
                        Remove
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}
    </>
  );
}
