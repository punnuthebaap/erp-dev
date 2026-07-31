'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import type { PaymentGateway } from '@erp/types';
import { Button, Card, EmptyState, Field, PageHeader } from '@/components/ui';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * Online payment setup.
 *
 * Two things on this screen are load-bearing and easy to get wrong by hand, so
 * neither is left to the admin: the provider list comes from the server (it is
 * what this build can actually verify), and the webhook URL is generated with
 * the school's own slug already in it — a typo there produces a signature
 * failure that is genuinely painful to diagnose from a gateway's dashboard.
 */
export default function OnlinePaymentPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();
  const [provider, setProvider] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState<string | null>(null);

  const providers = useQuery({
    queryKey: ['payment-providers'],
    queryFn: () => api.payments.providers(),
  });
  const gateways = useQuery({
    queryKey: ['payment-gateways'],
    queryFn: () => api.payments.gateways(),
  });
  const modes = useQuery({
    queryKey: ['payment-modes'],
    queryFn: () => api.fees.listPaymentModes(),
  });
  const events = useQuery({
    queryKey: ['webhook-events'],
    queryFn: () => api.payments.webhookEvents(),
  });

  const save = useMutation({
    mutationFn: (form: FormData) => {
      const text = (k: string) => {
        const v = String(form.get(k) ?? '').trim();
        // Undefined leaves the stored value alone. A blank secret field must not
        // wipe a secret the form was never allowed to show.
        return v === '' ? undefined : v;
      };
      return api.payments.saveGateway({
        provider,
        display_name: text('display_name'),
        key_id: text('key_id'),
        key_secret: text('key_secret'),
        webhook_secret: text('webhook_secret'),
        payment_mode_id: text('payment_mode_id'),
        is_test: form.get('is_test') === 'on',
        is_active: form.get('is_active') === 'on',
      });
    },
    onSuccess: (g) => {
      setError(null);
      setSaved(g.webhook_url ?? 'Saved.');
      void queryClient.invalidateQueries({ queryKey: ['payment-gateways'] });
    },
    onError: (e) => {
      setSaved(null);
      setError(e instanceof Error ? e.message : 'Could not save the gateway');
    },
  });

  if (!can('fee.manage')) {
    return <EmptyState title="You do not have permission to configure online payment" />;
  }

  const onlineModes = (modes.data ?? []).filter((m) => m.is_online);

  return (
    <>
      <PageHeader title="Online payment" />

      <Card className="mb-4">
        <h2 className="font-medium">Gateways</h2>
        {(gateways.data ?? []).length === 0 ? (
          <p className="mt-2 text-sm text-[var(--text-muted)]">
            No gateway configured yet. Until one is active and switched on, the pay button is hidden
            and any callback is refused.
          </p>
        ) : (
          <div className="mt-3 overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-[var(--text-muted)]">
                <tr>
                  <th className="py-2">Provider</th>
                  <th>Mode</th>
                  <th>Secrets</th>
                  <th>Status</th>
                  <th>Webhook URL</th>
                </tr>
              </thead>
              <tbody>
                {(gateways.data ?? []).map((g) => (
                  <GatewayRow key={g.id} gateway={g} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card className="mb-4">
        <h2 className="font-medium">Add or update a gateway</h2>
        <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
          Leave a secret blank to keep the one already stored — secrets are never sent back to this
          screen, so an empty box means &ldquo;unchanged&rdquo;, not &ldquo;clear it&rdquo;.
        </p>
        <form
          className="grid gap-4 sm:grid-cols-2"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate(new FormData(e.currentTarget));
          }}
        >
          <div className="flex flex-col gap-1.5">
            <label htmlFor="provider" className="text-sm font-medium">
              Provider
            </label>
            <select
              id="provider"
              required
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
              value={provider}
              onChange={(e) => setProvider(e.target.value)}
            >
              <option value="">Choose…</option>
              {(providers.data ?? []).map((p) => (
                <option key={p.name} value={p.name}>
                  {p.label}
                </option>
              ))}
            </select>
          </div>

          <Field label="Label (optional)" name="display_name" placeholder="School bank account" />
          <Field label="Key id" name="key_id" hint="Publishable — this one reaches the browser" />
          <Field label="Key secret" name="key_secret" type="password" autoComplete="off" />
          <Field
            label="Webhook secret"
            name="webhook_secret"
            type="password"
            autoComplete="off"
            hint="Required before the gateway can be switched on"
          />

          <div className="flex flex-col gap-1.5">
            <label htmlFor="payment_mode_id" className="text-sm font-medium">
              Book receipts under
            </label>
            <select
              id="payment_mode_id"
              name="payment_mode_id"
              className="rounded-lg border border-[var(--border)] bg-[var(--surface-raised)] px-3 py-2 text-sm"
            >
              <option value="">The school&rsquo;s default online mode</option>
              {onlineModes.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name} → account {m.account_code}
                </option>
              ))}
            </select>
          </div>

          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" name="is_test" defaultChecked />
            Test mode
          </label>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" name="is_active" />
            Switched on
          </label>

          {error && (
            <p role="alert" className="text-sm text-red-500 sm:col-span-2">
              {error}
            </p>
          )}
          {saved && (
            <p className="text-sm sm:col-span-2">
              Saved. Paste this into the gateway&rsquo;s dashboard as the webhook URL:
              <code className="mt-1 block break-all rounded bg-[var(--surface-raised)] p-2 text-xs">
                {saved}
              </code>
            </p>
          )}

          <div className="sm:col-span-2">
            <Button type="submit" loading={save.isPending} disabled={!provider}>
              Save gateway
            </Button>
          </div>
        </form>
      </Card>

      <Card>
        <h2 className="font-medium">Recent callbacks</h2>
        <p className="mt-1 mb-3 text-sm text-[var(--text-muted)]">
          Every delivery, including the refused ones. If a parent says they paid and no receipt
          exists, the answer is here.
        </p>
        {(events.data ?? []).length === 0 ? (
          <p className="text-sm text-[var(--text-muted)]">No callbacks received yet.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-[var(--text-muted)]">
                <tr>
                  <th className="py-2">When</th>
                  <th>Provider</th>
                  <th>Event</th>
                  <th>Signature</th>
                  <th>Result</th>
                </tr>
              </thead>
              <tbody>
                {(events.data ?? []).map((e) => (
                  <tr key={e.id} className="border-t border-[var(--border)]">
                    <td className="py-2 whitespace-nowrap">
                      {new Date(e.received_at).toLocaleString()}
                    </td>
                    <td>{e.provider}</td>
                    <td>{e.event_type || '—'}</td>
                    <td>
                      {e.signature_ok ? (
                        <span className="text-green-600">verified</span>
                      ) : (
                        <span className="text-red-500">failed</span>
                      )}
                    </td>
                    <td>
                      {e.status}
                      {e.error && (
                        <span className="block text-xs text-[var(--text-muted)]">{e.error}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </>
  );
}

function GatewayRow({ gateway }: { gateway: PaymentGateway }) {
  return (
    <tr className="border-t border-[var(--border)]">
      <td className="py-2">
        <span className="font-medium">{gateway.label}</span>
        {gateway.display_name && (
          <span className="block text-xs text-[var(--text-muted)]">{gateway.display_name}</span>
        )}
      </td>
      <td>{gateway.is_test ? 'Test' : 'Live'}</td>
      <td className="text-xs">
        <span className={gateway.has_webhook_secret ? 'text-green-600' : 'text-red-500'}>
          webhook {gateway.has_webhook_secret ? 'set' : 'missing'}
        </span>
      </td>
      <td>
        {gateway.is_active ? (
          <span className="text-green-600">on</span>
        ) : (
          <span className="text-[var(--text-muted)]">off</span>
        )}
      </td>
      <td className="max-w-xs truncate text-xs text-[var(--text-muted)]">{gateway.webhook_url}</td>
    </tr>
  );
}
