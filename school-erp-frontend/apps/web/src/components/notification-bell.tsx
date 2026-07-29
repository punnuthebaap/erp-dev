'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '@/lib/api';

/**
 * The in-app inbox. Polled rather than pushed: a WebSocket per signed-in user
 * is a connection budget the Stage-D single VPS does not have, and a 60-second
 * delay on a notice is not a product problem. Real-time arrives with the mobile
 * push channel, which is where it actually matters.
 */
export function NotificationBell() {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);

  const count = useQuery({
    queryKey: ['unread-count'],
    queryFn: () => api.notifications.unreadCount(),
    refetchInterval: 60_000,
    // The count is cheap and the inbox is not, so only the list waits for a click.
    retry: false,
  });

  const inbox = useQuery({
    queryKey: ['inbox'],
    queryFn: () => api.notifications.list(20),
    enabled: open,
  });

  const markRead = useMutation({
    mutationFn: (id: string) => api.notifications.markRead(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['inbox'] });
      void queryClient.invalidateQueries({ queryKey: ['unread-count'] });
    },
  });

  const unread = count.data?.unread ?? 0;

  return (
    <div className="relative">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-label={unread > 0 ? `Notifications, ${unread} unread` : 'Notifications'}
        className="relative rounded-lg border border-[var(--border)] px-3 py-1.5 text-sm hover:bg-[var(--surface-raised)]"
      >
        Notifications
        {unread > 0 && (
          <span className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-brand-600 text-[0.65rem] font-semibold text-white">
            {unread > 9 ? '9+' : unread}
          </span>
        )}
      </button>

      {open && (
        <div className="absolute right-0 z-10 mt-2 max-h-96 w-80 overflow-auto rounded-lg border border-[var(--border)] bg-[var(--surface)] shadow-lg">
          {inbox.isPending && (
            <p className="px-4 py-6 text-sm text-[var(--text-muted)]">Loading…</p>
          )}
          {inbox.data?.length === 0 && (
            <p className="px-4 py-6 text-sm text-[var(--text-muted)]">Nothing yet.</p>
          )}
          {inbox.data?.map((n) => (
            <button
              key={n.id}
              type="button"
              onClick={() => n.status !== 'read' && markRead.mutate(n.id)}
              className={`block w-full border-b border-[var(--border)] px-4 py-3 text-left last:border-0 hover:bg-[var(--surface-raised)] ${
                n.status === 'read' ? 'opacity-60' : ''
              }`}
            >
              <p className="text-sm font-medium">{n.subject ?? n.kind}</p>
              <p className="mt-1 text-xs text-[var(--text-muted)]">{n.body}</p>
              <p className="mt-1 text-[0.65rem] text-[var(--text-muted)]">
                {new Date(n.created_at).toLocaleString()}
              </p>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
