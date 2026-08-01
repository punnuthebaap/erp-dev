import { useQuery } from '@tanstack/react-query';
import { ActivityIndicator, ScrollView, StyleSheet, Text, View } from 'react-native';
import { formatMoney, toPaise, type StudentAccount } from '@erp/types';
import { api } from '@/lib/api';

/**
 * Fees, as a parent on a phone needs them.
 *
 * One question answered first — what do I owe — and the detail below it. The
 * office's dues register is a different screen on the web and stays there; the
 * server refuses it to an 'own' scope account anyway.
 *
 * `GET /students` is already narrowed to a parent's own children server-side, so
 * this makes no attempt to work out whose children these are.
 */
export default function FeesTab() {
  const children = useQuery({
    queryKey: ['my-children'],
    queryFn: () => api.students.list({ per_page: 20 }),
  });

  if (children.isPending) {
    return (
      <View style={{ padding: 32 }}>
        <ActivityIndicator />
      </View>
    );
  }

  const kids = children.data?.data ?? [];
  if (kids.length === 0) {
    return (
      <View style={s.empty}>
        <Text style={s.emptyText}>No students are linked to this account.</Text>
      </View>
    );
  }

  return (
    <ScrollView contentContainerStyle={s.root}>
      {kids.map((k) => (
        <ChildFees
          key={k.id}
          studentId={k.id}
          name={`${k.first_name} ${k.last_name ?? ''}`.trim()}
        />
      ))}
    </ScrollView>
  );
}

function ChildFees({ studentId, name }: { studentId: string; name: string }) {
  const account = useQuery({
    queryKey: ['fee-account', studentId],
    queryFn: () => api.fees.account(studentId),
  });

  if (account.isPending) {
    return (
      <View style={s.card}>
        <ActivityIndicator />
      </View>
    );
  }
  if (!account.data) return null;

  return <AccountCard account={account.data} name={name} />;
}

function AccountCard({ account, name }: { account: StudentAccount; name: string }) {
  const outstanding = toPaise(account.outstanding);
  const advance = toPaise(account.advance);
  const due = account.invoices.filter((i) => i.status === 'issued' && toPaise(i.outstanding) > 0);
  const receipts = account.payments.filter((p) => p.status === 'posted').slice(0, 3);

  return (
    <View style={s.card}>
      <Text style={s.name}>{name}</Text>
      <Text style={s.meta}>
        {account.admission_no}
        {account.class_name ? ` · ${account.class_name}` : ''}
      </Text>

      <Text style={s.label}>
        {outstanding > 0 ? 'Outstanding' : advance > 0 ? 'Paid in advance' : 'Fully paid'}
      </Text>
      <Text style={[s.amount, outstanding > 0 && s.amountDue]}>
        {outstanding > 0
          ? formatMoney(account.outstanding)
          : advance > 0
            ? formatMoney(account.advance)
            : formatMoney('0.00')}
      </Text>

      {due.length > 0 ? (
        <View style={s.section}>
          {due.map((i) => (
            <View key={i.id} style={s.row}>
              <View style={{ flex: 1 }}>
                <Text style={s.rowTitle}>{i.term_name}</Text>
                <Text style={i.is_overdue ? s.late : s.rowMeta}>
                  {i.is_overdue ? `${i.days_past_due} days past due` : `Due ${i.due_date}`}
                </Text>
              </View>
              <Text style={s.rowAmount}>{formatMoney(i.outstanding)}</Text>
            </View>
          ))}
          <Text style={s.note}>
            Pay at the school office, or from the parent portal on the web.
          </Text>
        </View>
      ) : (
        <Text style={s.note}>
          Nothing is outstanding right now.
          {advance > 0 ? ' The amount above is held against future instalments.' : ''}
        </Text>
      )}

      {receipts.length > 0 && (
        <View style={s.section}>
          <Text style={s.sectionTitle}>Recent receipts</Text>
          {receipts.map((p) => (
            <View key={p.id} style={s.row}>
              <View style={{ flex: 1 }}>
                <Text style={s.rowTitle}>{p.receipt_no}</Text>
                <Text style={s.rowMeta}>
                  {p.receipt_date} · {p.mode_name}
                </Text>
              </View>
              <Text style={s.rowAmount}>{formatMoney(p.amount)}</Text>
            </View>
          ))}
        </View>
      )}
    </View>
  );
}

const s = StyleSheet.create({
  root: { padding: 16, gap: 16 },
  empty: { flex: 1, justifyContent: 'center', alignItems: 'center', padding: 32 },
  emptyText: { color: '#64748b', textAlign: 'center' },
  card: {
    backgroundColor: '#fff',
    borderRadius: 12,
    padding: 16,
    borderWidth: 1,
    borderColor: '#e2e8f0',
  },
  name: { fontSize: 17, fontWeight: '600' },
  meta: { color: '#64748b', fontSize: 13, marginTop: 2 },
  label: { color: '#64748b', fontSize: 13, marginTop: 14 },
  amount: { fontSize: 28, fontWeight: '600', marginTop: 2 },
  amountDue: { color: '#b91c1c' },
  section: { marginTop: 16, gap: 10 },
  sectionTitle: { fontSize: 13, fontWeight: '600', color: '#334155' },
  row: { flexDirection: 'row', alignItems: 'center', gap: 12 },
  rowTitle: { fontWeight: '500' },
  rowMeta: { color: '#64748b', fontSize: 12, marginTop: 1 },
  late: { color: '#b91c1c', fontSize: 12, marginTop: 1 },
  rowAmount: { fontVariant: ['tabular-nums'], fontWeight: '500' },
  note: { color: '#64748b', fontSize: 13, marginTop: 12, lineHeight: 18 },
});
