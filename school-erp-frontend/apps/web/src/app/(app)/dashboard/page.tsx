'use client';

import { Card, PageHeader } from '@/components/ui';
import { useSession } from '@/lib/session';

export default function DashboardPage() {
  const { user, tenant, permissions } = useSession();

  return (
    <>
      <PageHeader title={`Good day, ${user?.full_name.split(' ')[0] ?? ''}`} />

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <Card>
          <p className="text-xs text-[var(--text-muted)]">School</p>
          <p className="mt-1 font-medium">{tenant?.name ?? 'Platform Console'}</p>
        </Card>
        <Card>
          <p className="text-xs text-[var(--text-muted)]">Role</p>
          <p className="mt-1 font-medium capitalize">{user?.role_key.replace('_', ' ')}</p>
        </Card>
        <Card>
          <p className="text-xs text-[var(--text-muted)]">Permissions granted</p>
          <p className="mt-1 font-medium">{Object.keys(permissions).length}</p>
        </Card>
      </div>

      {/* R2 replaces this with real KPI tiles: today's collection, attendance %,
          pending approvals, defaulter count. Nothing to chart until Attendance
          and Fees exist. */}
      <Card className="mt-4">
        <p className="text-sm text-[var(--text-muted)]">
          Attendance, fee collection and approval widgets appear here once those modules ship.
        </p>
      </Card>
    </>
  );
}
