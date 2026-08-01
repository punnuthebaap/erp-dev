'use client';

import clsx from 'clsx';
import Link from 'next/link';
import { usePathname, useRouter } from 'next/navigation';
import { useEffect } from 'react';
import { NotificationBell } from '@/components/notification-bell';
import { Button } from '@/components/ui';
import { visibleNav } from '@/lib/nav';
import { useSession } from '@/lib/session';

export default function AppLayout({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const pathname = usePathname();
  const { user, tenant, status, permissions, logout } = useSession();

  useEffect(() => {
    if (status === 'anonymous') router.replace('/login');
  }, [status, router]);

  if (status !== 'authenticated' || !user) {
    return (
      <div className="grid min-h-dvh place-items-center text-sm text-[var(--text-muted)]">
        Loading…
      </div>
    );
  }

  const items = visibleNav(permissions, user.tenant_id === null);
  const sections = [...new Set(items.map((i) => i.section))];

  return (
    <div className="grid min-h-dvh grid-cols-[15rem_1fr] max-md:grid-cols-1">
      <aside className="border-r border-[var(--border)] p-4 max-md:hidden">
        <div className="mb-6 px-2">
          <p className="truncate text-sm font-semibold">{tenant?.name ?? 'Platform Console'}</p>
          <p className="truncate text-xs text-[var(--text-muted)]">
            {user.full_name} · {user.role_key.replace('_', ' ')}
          </p>
        </div>

        <nav className="flex flex-col gap-4">
          {sections.map((section) => (
            <div key={section}>
              <p className="mb-1 px-2 text-[0.7rem] font-semibold tracking-wide text-[var(--text-muted)] uppercase">
                {section}
              </p>
              {items
                .filter((i) => i.section === section)
                .map((item) => (
                  <Link
                    key={item.href}
                    href={item.href}
                    aria-current={pathname === item.href ? 'page' : undefined}
                    className={clsx(
                      'block rounded-lg px-2 py-1.5 text-sm',
                      pathname === item.href
                        ? 'bg-brand-100 font-medium text-brand-700'
                        : 'hover:bg-[var(--surface-raised)]',
                    )}
                  >
                    {item.label}
                  </Link>
                ))}
            </div>
          ))}
        </nav>

        <Button variant="ghost" className="mt-6 w-full" onClick={() => void logout()}>
          Sign out
        </Button>
      </aside>

      <div className="flex min-w-0 flex-col">
        <header className="flex items-center justify-end gap-3 border-b border-[var(--border)] px-6 py-3 md:px-8">
          <NotificationBell />
        </header>
        <main className="p-6 md:p-8">{children}</main>
      </div>
    </div>
  );
}
