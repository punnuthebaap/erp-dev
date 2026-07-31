'use client';

import { useQuery } from '@tanstack/react-query';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * A branch picker that appears **only when it has to**.
 *
 * The server resolves a write's branch on its own in two of the three cases: a
 * branch-scoped user always writes to their own branch, and a school with one
 * branch has no ambiguity to resolve. It is only a school-wide user at a
 * *multi*-branch school who genuinely has to say which campus they mean.
 *
 * Rendering the field unconditionally would put a mandatory dropdown with one
 * option in front of every single-campus school, which is most of them. Omitting
 * it entirely is what produced "branch_id is required for school-wide users" —
 * the school's own owner could not create anything.
 *
 * So: fetch the branches, and render nothing at all unless there is a real
 * choice to make.
 */
export function BranchSelect({
  value,
  onChange,
  label = 'Branch',
}: {
  value: string;
  onChange: (branchId: string) => void;
  label?: string;
}) {
  const { can } = useSession();

  const branches = useQuery({
    queryKey: ['branches'],
    queryFn: () => api.tenant.listBranches(),
    // Every screen that writes uses this; it changes about once a year.
    staleTime: 5 * 60 * 1000,
    enabled: can('tenant.read'),
  });

  const list = (branches.data ?? []).filter((b) => b.is_active);

  // One branch, none loaded yet, or a user without tenant.read: the server knows
  // what to do and the field would only be noise.
  if (list.length < 2) return null;

  return (
    <label className="flex flex-col gap-1 text-sm">
      <span className="font-medium">{label}</span>
      <select
        className="rounded-md border border-[var(--border)] bg-[var(--surface)] px-3 py-2 text-sm"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        required
      >
        <option value="">Select a branch…</option>
        {list.map((b) => (
          <option key={b.id} value={b.id}>
            {b.name}
          </option>
        ))}
      </select>
    </label>
  );
}

/**
 * True when the school has more than one branch, so a caller can require the
 * selection before submitting. Kept beside the component so the two cannot
 * disagree about what "needs a branch" means.
 */
export function useNeedsBranch(): boolean {
  const { can } = useSession();
  const branches = useQuery({
    queryKey: ['branches'],
    queryFn: () => api.tenant.listBranches(),
    staleTime: 5 * 60 * 1000,
    enabled: can('tenant.read'),
  });
  return (branches.data ?? []).filter((b) => b.is_active).length > 1;
}
