'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useMemo, useState } from 'react';
import type { NoticeCategory, NoticeTarget, NotifyChannel } from '@erp/types';
import { NOTICE_CATEGORIES } from '@erp/types';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

const CHANNELS: ReadonlyArray<{
  value: NotifyChannel;
  label: string;
  hint?: string;
}> = [
  { value: 'in_app', label: 'In-app' },
  { value: 'push', label: 'Push', hint: 'needs the app installed' },
  { value: 'sms', label: 'SMS' },
  { value: 'whatsapp', label: 'WhatsApp' },
];

/**
 * Notice board. One list endpoint, two shapes: an author sees drafts and read
 * counts, everyone else sees only what they are addressed by.
 *
 * Publishing is a separate, confirmed step — it pushes to every recipient's
 * phone and cannot be recalled.
 */
export default function NoticesPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [composing, setComposing] = useState(false);

  const canManage = can('notice.manage');
  const canPublish = can('notice.publish');

  const notices = useQuery({
    queryKey: ['notices'],
    queryFn: () => api.notices.list(),
  });

  const create = useMutation({
    mutationFn: (form: FormData) => {
      const channels = CHANNELS.map((c) => c.value).filter((c) => form.get(`ch_${c}`) === 'on');
      const audience = String(form.get('audience') ?? 'all');
      const targets: NoticeTarget[] =
        audience === 'all'
          ? [{ target_type: 'all' }]
          : [
              {
                target_type: 'role',
                role_key: audience as 'student' | 'parent' | 'staff',
              },
            ];

      return api.notices.create({
        title: String(form.get('title') ?? ''),
        body: String(form.get('body') ?? ''),
        category: String(form.get('category') ?? 'general') as NoticeCategory,
        channels: channels.length > 0 ? channels : ['in_app'],
        targets,
      });
    },
    onSuccess: () => {
      setComposing(false);
      void queryClient.invalidateQueries({ queryKey: ['notices'] });
    },
  });

  const publish = useMutation({
    mutationFn: (id: string) => api.notices.publish(id),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['notices'] });
      alert(
        res.recipients === 0
          ? 'Published, but nobody matched the audience.'
          : `Published and queued for ${res.recipients} recipients.`,
      );
    },
  });

  const markRead = useMutation({
    mutationFn: (id: string) => api.notices.markRead(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['notices'] }),
  });

  const list = notices.data ?? [];
  const unread = useMemo(() => list.filter((n) => !n.is_read).length, [list]);

  if (!can('notice.read')) return <EmptyState title="You do not have access to notices" />;

  return (
    <>
      <PageHeader
        title="Notices"
        action={
          canManage && !composing ? (
            <Button onClick={() => setComposing(true)}>New notice</Button>
          ) : null
        }
      />

      {composing && (
        <Card className="mb-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate(new FormData(e.currentTarget));
            }}
            className="grid gap-4"
          >
            <label className="flex flex-col gap-1.5 text-sm">
              <span className="font-medium">Title</span>
              <input
                name="title"
                required
                minLength={3}
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              />
            </label>

            <label className="flex flex-col gap-1.5 text-sm">
              <span className="font-medium">Message</span>
              <textarea
                name="body"
                required
                rows={5}
                className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              />
            </label>

            <div className="flex flex-wrap gap-4">
              <label className="flex flex-col gap-1.5 text-sm">
                <span className="font-medium">Category</span>
                <select
                  name="category"
                  className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
                >
                  {NOTICE_CATEGORIES.map((c) => (
                    <option key={c.value} value={c.value}>
                      {c.label}
                    </option>
                  ))}
                </select>
              </label>

              <label className="flex flex-col gap-1.5 text-sm">
                <span className="font-medium">Send to</span>
                <select
                  name="audience"
                  className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
                >
                  <option value="all">Everyone</option>
                  <option value="parent">All parents</option>
                  <option value="student">All students</option>
                  <option value="staff">All staff</option>
                </select>
              </label>
            </div>

            <fieldset className="flex flex-col gap-1.5 text-sm">
              <legend className="mb-1 font-medium">Send over</legend>
              <div className="flex flex-wrap gap-4">
                {CHANNELS.map((c) => (
                  <label key={c.value} className="flex items-center gap-2">
                    <input
                      type="checkbox"
                      name={`ch_${c.value}`}
                      defaultChecked={c.value === 'in_app'}
                    />
                    {c.label}
                    {c.hint && <span className="text-xs text-[var(--text-muted)]">({c.hint})</span>}
                  </label>
                ))}
              </div>
              <p className="text-xs text-[var(--text-muted)]">
                Channels are tried in this order and the first one that reaches each person wins, so
                a parent without WhatsApp still gets an SMS.
              </p>
            </fieldset>

            {create.error && (
              <p role="alert" className="text-sm text-red-500">
                {create.error.message}
              </p>
            )}

            <div className="flex gap-2">
              <Button type="submit" loading={create.isPending}>
                Save as draft
              </Button>
              <Button type="button" variant="ghost" onClick={() => setComposing(false)}>
                Cancel
              </Button>
            </div>
          </form>
        </Card>
      )}

      {!canManage && unread > 0 && (
        <p className="mb-3 text-sm text-[var(--text-muted)]">
          {unread} unread notice{unread === 1 ? '' : 's'}
        </p>
      )}

      {notices.isPending && <p className="text-sm text-[var(--text-muted)]">Loading…</p>}
      {list.length === 0 && !notices.isPending && (
        <EmptyState
          title="No notices yet"
          hint={canManage ? 'Post one and publish it when you are ready.' : undefined}
        />
      )}

      <div className="grid gap-3">
        {list.map((n) => (
          <Card key={n.id} className={!canManage && !n.is_read ? 'border-brand-500' : undefined}>
            <div className="flex flex-wrap items-start gap-3">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="font-medium">{n.title}</h3>
                  <span className="rounded-full bg-[var(--surface-raised)] px-2 py-0.5 text-xs capitalize">
                    {n.category}
                  </span>
                  {n.status !== 'published' && (
                    <span className="rounded-full bg-amber-500/15 px-2 py-0.5 text-xs text-amber-700 capitalize dark:text-amber-400">
                      {n.status}
                    </span>
                  )}
                </div>
                <p className="mt-2 text-sm whitespace-pre-wrap">{n.body}</p>

                <p className="mt-3 text-xs text-[var(--text-muted)]">
                  {n.published_at
                    ? new Date(n.published_at).toLocaleString()
                    : `Drafted ${new Date(n.created_at).toLocaleDateString()}`}
                  {canManage && n.targets && n.targets.length > 0 && (
                    <> · {n.targets.map((t) => t.label).join(', ')}</>
                  )}
                  {canManage && n.status === 'published' && <> · {n.read_count} read</>}
                </p>
              </div>

              <div className="flex gap-2">
                {canPublish && n.status === 'draft' && (
                  <Button
                    loading={publish.isPending}
                    onClick={() => {
                      if (
                        confirm(
                          `Publish "${n.title}"? This sends it out immediately and cannot be undone.`,
                        )
                      )
                        publish.mutate(n.id);
                    }}
                  >
                    Publish
                  </Button>
                )}
                {!canManage && !n.is_read && (
                  <Button variant="ghost" onClick={() => markRead.mutate(n.id)}>
                    Mark read
                  </Button>
                )}
              </div>
            </div>
          </Card>
        ))}
      </div>
    </>
  );
}
